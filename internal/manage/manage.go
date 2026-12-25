// Package manage installs, starts, stops and reports on the services.
package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/releases"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// Manager runs mazu's operations for the current user.
type Manager struct {
	out   io.Writer
	paths paths
	store config.Store
}

// New returns a Manager that reports to out.
func New(out io.Writer) (*Manager, error) {
	if err := host.UseProgramFolders(); err != nil {
		return nil, err
	}
	paths, err := newPaths()
	if err != nil {
		return nil, err
	}
	return &Manager{out: out, paths: paths, store: config.Store{Directory: paths.data}}, nil
}

func (m *Manager) composeArgs(args ...string) []string {
	command := []string{"compose", "--progress", "quiet"}
	for _, file := range m.composeFiles() {
		command = append(command, "--file", file)
	}
	return append(command, args...)
}

// compose runs `docker compose` on the rootless daemon. Input may be nil. What the command
// prints only matters when it fails.
func (m *Manager) compose(ctx context.Context, input io.Reader, args ...string) error {
	if _, err := m.docker(ctx, input, m.composeArgs(args...)...); err != nil {
		return fmt.Errorf("docker compose %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// dockerEnvironment leaves out what would lead Docker to another daemon, or Compose to other
// files or another media path.
func dockerEnvironment() []string {
	environment := slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return name == "DOCKER_HOST" || name == "DOCKER_CONTEXT" ||
			strings.HasPrefix(name, "COMPOSE_") || strings.HasPrefix(name, "MAZU_")
	})
	return append(environment, "DOCKER_HOST="+docker.Host())
}

// docker runs the Docker CLI on the rootless daemon and returns what it prints.
func (m *Manager) docker(ctx context.Context, input io.Reader, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "docker", args...)
	command.Env = dockerEnvironment()
	command.Stdin = input
	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w\n%s", err, output)
	}
	return string(output), nil
}

// Up starts listening now and after every reboot. The daemon stops until the first use.
func (m *Manager) Up(ctx context.Context) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := m.up(ctx); err != nil {
		return err
	}
	_, err = fmt.Fprintln(m.out, "mazu is on, and services start when they are needed")
	return err
}

func (m *Manager) up(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	// A failed listener would stay closed.
	if err := supervisor.ClearFailures(ctx); err != nil {
		return err
	}
	return supervisor.Up(ctx, m.reportMedia(configuration))
}

// Down stops every service and stops listening, also after a reboot.
func (m *Manager) Down(ctx context.Context) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := supervisor.Down(ctx); err != nil {
		return err
	}
	fmt.Fprintln(m.out, "mazu is off")
	m.printFact("next", underHome(m.command())+" up")
	return nil
}

// reportMedia tells the user when the media disk is missing and returns whether it is there.
func (m *Manager) reportMedia(configuration config.Config) bool {
	err := media.CheckMounted(configuration.Media, configuration.MediaID)
	if err != nil {
		fmt.Fprintf(m.out, "services that need the media disk are off: %v\n", err)
	}
	return err == nil
}

// whileAwake runs step while services are up, and lets each sleep once it is idle: a download from
// before may go on as they wake. A command of the user starts them even after failures.
func (m *Manager) whileAwake(ctx context.Context, step func() error, services ...string) error {
	if err := supervisor.ClearFailures(ctx); err != nil {
		return err
	}
	release, err := supervisor.Hold(ctx, services...)
	if err != nil {
		return err
	}
	failures := []error{step()}
	for _, service := range services {
		failures = append(failures, supervisor.HandOver(context.WithoutCancel(ctx), service))
	}
	return errors.Join(errors.Join(failures...), release())
}

// overview is every service and the address on the tailnet of each port that is published there.
type overview struct {
	services       []mcp.Service
	tailnet        map[int]string
	tailnetProblem error // Why the addresses there are unknown.
}

// look asks the supervisor and Tailscale at once about every service, without waking any of them.
func look(ctx context.Context, configuration config.Config) (seen overview, err error) {
	names := make([]string, len(stack.Services))
	for i, s := range stack.Services {
		names[i] = s.Name
	}
	var states []supervisor.State
	if err := parallel(
		func() (err error) {
			states, err = supervisor.Show(ctx, names...)
			return err
		},
		func() error {
			seen.tailnet, seen.tailnetProblem = servedOnTailnet(ctx)
			return nil
		},
	); err != nil {
		return seen, err
	}
	seen.services = make([]mcp.Service, len(stack.Services))
	for i, s := range stack.Services {
		seen.services[i] = mcp.Service{
			Name: s.Name, State: string(states[i]),
			Addresses: addresses(configuration, s, seen.tailnet),
		}
	}
	return seen, nil
}

// Status prints the state and address of every service without waking any of them.
func (m *Manager) Status(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	var seen overview
	var newer string
	if err := parallel(
		func() (err error) {
			seen, err = look(ctx, configuration)
			return err
		},
		func() error {
			newer = m.newerRelease(ctx)
			return nil
		},
	); err != nil {
		return err
	}
	if err := m.printServices(configuration, seen.services, seen.tailnet); err != nil {
		return err
	}
	if seen.tailnetProblem != nil && len(configuration.Tailnet.Ports) > 0 {
		fmt.Fprintf(m.out, "\nthe addresses on the tailnet are unknown: %v\n",
			seen.tailnetProblem)
	}
	if media.CheckMounted(configuration.Media, configuration.MediaID) != nil {
		fmt.Fprintln(m.out)
		m.reportMedia(configuration)
	}
	if newer != "" {
		fmt.Fprintf(m.out, "\n%s is out\n", releases.Name(newer))
		m.printFact("next", underHome(m.command())+" update")
	}
	return m.checkLANAddress(configuration.LANAddress)
}
