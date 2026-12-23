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
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/host"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// Manager runs projpira's operations for the current user.
type Manager struct {
	out   io.Writer
	paths paths
}

// New returns a Manager that reports to out.
func New(out io.Writer) (*Manager, error) {
	paths, err := newPaths()
	if err != nil {
		return nil, err
	}
	return &Manager{out: out, paths: paths}, nil
}

// Install checks the host, writes every file, downloads the images and starts listening.
func (m *Manager) Install(ctx context.Context) error {
	if err := host.Check(ctx); err != nil {
		return err
	}
	if err := m.writeFiles(); err != nil {
		return err
	}
	if err := m.compose(ctx, "pull", "--quiet"); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := m.Up(ctx); err != nil {
		return err
	}
	return m.Status(ctx)
}

func (m *Manager) writeFiles() error {
	if err := m.installBinary(); err != nil {
		return err
	}
	compose, err := stack.ComposeFile()
	if err != nil {
		return err
	}
	if err := writeFile(m.paths.compose(), compose, 0o644); err != nil {
		return err
	}
	units, err := m.units()
	if err != nil {
		return err
	}
	for name, content := range units {
		if err := writeFile(filepath.Join(m.paths.units, name), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) installBinary() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	content, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	return writeFile(m.paths.binary, content, 0o755)
}

func (m *Manager) units() (map[string][]byte, error) {
	proxy, err := host.SocketProxy()
	if err != nil {
		return nil, err
	}
	dockerCommand, err := exec.LookPath("docker")
	if err != nil {
		return nil, err
	}
	compose := append([]string{dockerCommand}, m.composeArgs("--progress", "quiet")...)
	return stack.Units(stack.Commands{
		Binary:      m.paths.binary,
		Compose:     strings.Join(compose, " "),
		SocketProxy: proxy,
	})
}

func (m *Manager) composeArgs(args ...string) []string {
	return append([]string{"compose", "--file", m.paths.compose()}, args...)
}

func (m *Manager) compose(ctx context.Context, args ...string) error {
	command := exec.CommandContext(ctx, "docker", m.composeArgs(args...)...)
	command.Env = append(os.Environ(), "DOCKER_HOST="+docker.Host())
	command.Stdout, command.Stderr = m.out, os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("docker compose %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// Up starts listening now and after every reboot. The daemon stops until the first use.
func (m *Manager) Up(ctx context.Context) error {
	units := append([]string{"enable", "--now", stack.SettleUnit}, stack.Sockets()...)
	return systemd.Run(ctx, units...)
}

// Down stops every service and stops listening, also after a reboot.
func (m *Manager) Down(ctx context.Context) error {
	units := append([]string{"disable", "--now", stack.SettleUnit}, stack.Sockets()...)
	err := systemd.Run(ctx, units...)
	return errors.Join(err, systemd.Run(ctx, "stop", stack.DockerUnit))
}

// Uninstall removes everything projpira installed except the configuration volumes.
func (m *Manager) Uninstall(ctx context.Context) error {
	units, err := m.units()
	if err != nil {
		return err
	}
	if err := m.Down(ctx); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "start", "docker.service"); err != nil {
		return err
	}
	if err := m.compose(ctx, "down"); err != nil {
		return err
	}
	if err := m.ReleaseDocker(ctx); err != nil {
		return err
	}
	files := []string{m.paths.compose(), m.paths.binary}
	for name := range units {
		files = append(files, filepath.Join(m.paths.units, name))
	}
	if err := removeFiles(files...); err != nil {
		return err
	}
	return systemd.Run(ctx, "daemon-reload")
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

// Status prints the state and address of every service without waking any of them.
func (m *Manager) Status(ctx context.Context) error {
	names := make([]string, 0, 2*len(stack.Services))
	for _, s := range stack.Services {
		names = append(names, s.Socket(), s.Unit())
	}
	units, err := systemd.Show(ctx, names...)
	if err != nil {
		return err
	}
	table := tabwriter.NewWriter(m.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SERVICE\tSTATE\tADDRESS")
	for i, s := range stack.Services {
		state := stateOf(units[2*i], units[2*i+1])
		fmt.Fprintf(table, "%s\t%s\thttp://127.0.0.1:%d\n", s.Name, state, s.Port)
	}
	return table.Flush()
}
