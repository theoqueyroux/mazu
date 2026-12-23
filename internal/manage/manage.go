// Package manage installs, starts, stops and reports on the services.
package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/theoqueyroux/projpira/internal/config"
	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/files"
	"github.com/theoqueyroux/projpira/internal/mcp"
	"github.com/theoqueyroux/projpira/internal/media"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// Manager runs projpira's operations for the current user.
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

// docker runs the Docker CLI on the rootless daemon and returns what it prints.
func (m *Manager) docker(ctx context.Context, input io.Reader, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "docker", args...)
	command.Env = append(os.Environ(), "DOCKER_HOST="+docker.Host())
	command.Stdin = input
	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w\n%s", err, output)
	}
	return string(output), nil
}

// Up starts listening now and after every reboot. The daemon stops until the first use.
func (m *Manager) Up(ctx context.Context) error {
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
	units, err := m.wakers()
	if err != nil {
		return err
	}
	err = systemd.Run(ctx, append([]string{"disable", "--now"}, units...)...)
	return errors.Join(err, systemd.Run(ctx, "stop", stack.DockerUnit))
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
	err := media.CheckMounted(configuration.Media)
	if err != nil {
		fmt.Fprintf(m.out, "\nServices that need the media disk are off: %v\n", err)
	}
	return err == nil
}

// Uninstall removes everything projpira installed except the configuration and the media.
func (m *Manager) Uninstall(ctx context.Context) error {
	if _, err := m.store.Load(); err != nil {
		return err
	}
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := m.forgetAccess(ctx); err != nil {
		return err
	}
	if err := m.Down(ctx); err != nil {
		return err
	}
	if err := m.whileHolding(ctx, func() error {
		return m.compose(ctx, nil, "down")
	}, stack.DockerUnit); err != nil {
		return err
	}
	// Its stop runs the binary, so that must not be gone yet.
	if err := systemd.Run(ctx, "stop", stack.DockerUnit); err != nil {
		return err
	}
	units, err := filepath.Glob(filepath.Join(m.paths.units, "projpira-*"))
	if err != nil {
		return err
	}
	// Directories hold what the user changed with `systemctl edit`.
	units = slices.DeleteFunc(units, func(path string) bool { return filepath.Ext(path) == ".d" })
	owned := append(units, m.paths.compose(), m.paths.mounts, m.paths.binary)
	if err := files.Remove(owned...); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	_, err = fmt.Fprintf(m.out, "Removed. The service configuration stays in Docker volumes "+
		"and %s, and your media was not touched.\n", m.paths.data)
	return err
}

// clearFailures also resets how often the units started lately.
func clearFailures(ctx context.Context) error {
	return systemd.Run(ctx, "reset-failed", "projpira-*")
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

// ReleaseDocker stops the daemon unless it runs containers projpira did not create.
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
	return systemd.Run(ctx, "stop", "--no-block", "docker.service")
}

// serviceStates asks systemd about every service without waking any of them.
func serviceStates(
	ctx context.Context, configuration config.Config,
) ([]mcp.Service, error) {
	names := make([]string, 0, 2*len(stack.Services))
	for _, s := range stack.Services {
		names = append(names, s.Socket(), s.Unit())
	}
	units, err := systemd.Show(ctx, names...)
	if err != nil {
		return nil, err
	}
	services := make([]mcp.Service, len(stack.Services))
	for i, s := range stack.Services {
		services[i] = mcp.Service{
			Name: s.Name, State: string(stateOf(units[2*i], units[2*i+1])),
			Addresses: addresses(configuration, s),
		}
	}
	return services, nil
}

// Status prints the state and address of every service without waking any of them.
func (m *Manager) Status(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	services, err := serviceStates(ctx, configuration)
	if err != nil {
		return err
	}
	if err := m.printServices(configuration, services); err != nil {
		return err
	}
	m.reportMedia(configuration)
	return nil
}
