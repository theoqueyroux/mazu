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
	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// Manager runs mazu's operations for the current user.
type Manager struct {
	out   io.Writer
	paths paths
	store config.Store
}

// New returns a Manager that reports to out.
func New(out io.Writer) (*Manager, error) {
	paths, err := newPaths()
	if err != nil {
		return nil, err
	}
	return &Manager{out: out, paths: paths, store: config.Store{Directory: paths.data}}, nil
}

func (m *Manager) composeArgs(args ...string) []string {
	return append(
		[]string{"compose", "--progress", "quiet",
			"--file", m.paths.compose(), "--file", m.paths.images()}, args...)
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
	return m.up(ctx)
}

func (m *Manager) up(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	// A failed socket would stay closed.
	if err := clearFailures(ctx); err != nil {
		return err
	}
	units, err := m.wakers()
	if err != nil {
		return err
	}
	if err := systemd.Run(ctx, append([]string{"enable"}, units...)...); err != nil {
		return err
	}
	if !m.reportMedia(configuration) {
		// The sockets left out cannot start now; systemd opens them with the media disk.
		units = slices.DeleteFunc(units, isMediaSocket)
	}
	return systemd.Run(ctx, append([]string{"start"}, units...)...)
}

// Down stops every service and stops listening, also after a reboot.
func (m *Manager) Down(ctx context.Context) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	return m.down(ctx)
}

func (m *Manager) down(ctx context.Context) error {
	if !m.hasUnit(stack.DockerUnit) {
		return nil // Nothing is installed that could run.
	}
	err := m.stopListening(ctx)
	err = errors.Join(err, untilStopped(func() error {
		return systemd.Run(ctx, "stop", stack.DockerUnit)
	}))
	// What asked for a service meanwhile started a socket again, and one that was about to sleep
	// may have made a timer.
	return errors.Join(err, m.stopListening(ctx))
}

func (m *Manager) stopListening(ctx context.Context) error {
	wakers, err := m.wakers()
	if err != nil {
		return err
	}
	// An interrupted install wrote only some.
	units := slices.DeleteFunc(wakers, func(unit string) bool { return !m.hasUnit(unit) })
	if len(units) == 0 {
		return nil
	}
	return systemd.Run(ctx, append([]string{"disable", "--now"}, units...)...)
}

// wakers lists every unit that can wake a service, now or at boot.
func (m *Manager) wakers() ([]string, error) {
	timers, err := m.timers()
	return slices.Concat([]string{stack.SettleUnit}, stack.Sockets(), timers), err
}

func isMediaSocket(unit string) bool {
	return slices.ContainsFunc(stack.Services, func(s stack.Service) bool {
		return s.NeedsMedia && s.Socket() == unit
	})
}

// reportMedia tells the user when the media disk is missing and returns whether it is there.
func (m *Manager) reportMedia(configuration config.Config) bool {
	err := media.CheckMounted(configuration.Media, configuration.MediaID)
	if err != nil {
		fmt.Fprintf(m.out, "\nServices that need the media disk are off: %v\n", err)
	}
	return err == nil
}

// clearFailures also resets how often the units started lately.
func clearFailures(ctx context.Context) error {
	return systemd.Run(ctx, "reset-failed", "mazu-*")
}

// whileHolding runs step while units are kept active. A command of the user starts them even
// after failures or many starts, which systemd would refuse.
func (m *Manager) whileHolding(ctx context.Context, step func() error, units ...string) error {
	if err := clearFailures(ctx); err != nil {
		return err
	}
	release, err := systemd.Hold(ctx, units...)
	if err != nil {
		return err
	}
	return errors.Join(step(), release())
}

// whileAwake runs step while services are up, and lets each sleep once it is idle: a download from
// before may go on as they wake.
func (m *Manager) whileAwake(ctx context.Context, step func() error, services ...string) error {
	units := make([]string, len(services))
	for i, service := range services {
		units[i] = stack.ByName(service).Unit()
	}
	return m.whileHolding(ctx, func() error {
		failures := []error{step()}
		for i, service := range services {
			failures = append(failures, systemd.HandOver(
				context.WithoutCancel(ctx), units[i], stack.ByName(service).HoldUnit()))
		}
		return errors.Join(failures...)
	}, units...)
}

// ReleaseDocker stops the daemon unless it runs containers mazu did not create.
// It leaves the daemon alone when that cannot be determined.
func (m *Manager) ReleaseDocker(ctx context.Context) error {
	foreign, err := docker.NewClient().ForeignContainers(ctx, stack.Project)
	if err != nil {
		return fmt.Errorf("leave Docker running: %w", err)
	}
	if len(foreign) > 0 {
		names := strings.Join(foreign, " ")
		_, err := fmt.Fprintln(m.out, "Docker keeps running for other containers:", names)
		return err
	}
	// Docker's unit allows few starts per minute, which on-demand use would exhaust.
	if err := systemd.Run(ctx, "reset-failed", "docker.service"); err != nil {
		return err
	}
	// Waiting here would deadlock: systemd stops docker.service after the caller's unit.
	// It fails if a service asked for the daemon meanwhile, whose start it would cancel.
	return systemd.Run(ctx, "stop", "--no-block", "--job-mode=fail", "docker.service")
}

// overview is every service and the address on the tailnet of each port that is published there.
type overview struct {
	services       []mcp.Service
	tailnet        map[int]string
	tailnetProblem error // Why the addresses there are unknown.
}

// look asks systemd and Tailscale at once about every service, without waking any of them.
func look(ctx context.Context, configuration config.Config) (seen overview, err error) {
	names := make([]string, 0, 2*len(stack.Services))
	for _, s := range stack.Services {
		names = append(names, s.Socket(), s.Unit())
	}
	var units []systemd.Unit
	if err := parallel(
		func() (err error) {
			units, err = systemd.Show(ctx, names...)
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
			Name: s.Name, State: stateOf(units[2*i], units[2*i+1]),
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
	seen, err := look(ctx, configuration)
	if err != nil {
		return err
	}
	if err := m.printServices(seen.services, seen.tailnet); err != nil {
		return err
	}
	if seen.tailnetProblem != nil && len(configuration.Tailnet.Ports) > 0 {
		fmt.Fprintf(m.out, "\nThe addresses on the tailnet are unknown: %v\n",
			seen.tailnetProblem)
	}
	m.reportMedia(configuration)
	return m.checkLANAddress(configuration.LANAddress)
}
