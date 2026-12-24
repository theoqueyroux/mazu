package manage

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/jellyfin"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/solver"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// composeFiles are read in this order.
func (m *Manager) composeFiles() []string { return []string{m.paths.compose(), m.paths.images()} }

// writeHostFiles writes what the containers need besides the Compose files.
func (m *Manager) writeHostFiles(configuration config.Config) error {
	if err := m.createWakeDirectory(); err != nil {
		return err
	}
	mounts, err := qbittorrent.MountSpec(configuration.Media)
	if err != nil {
		return err
	}
	return files.Write(m.paths.mounts, mounts, 0o644)
}

// createWakeDirectory lets the users of containers in, whatever the umask of the shell is.
func (m *Manager) createWakeDirectory() error {
	if err := os.MkdirAll(m.paths.wake(), 0o755); err != nil {
		return err
	}
	return os.Chmod(m.paths.wake(), 0o755)
}

func jellyfinMachine(config.Config) jellyfin.Machine {
	return jellyfin.Machine{Library: "/media/library"}
}

func (m *Manager) setUpJellyfin(ctx context.Context, configuration config.Config) error {
	input, err := jellyfin.SetupInput(configuration.Login.Username, configuration.Login.Password)
	if err != nil {
		return err
	}
	const setup = "jellyfin-setup"
	// One that a killed install left running still writes to the same database.
	_, err = docker.NewClient().WaitForExit(ctx, stack.Project, setup)
	if err != nil && !errors.Is(err, docker.ErrNoContainer) {
		return err
	}
	return m.compose(ctx, bytes.NewReader(input), "run", "--rm", "--no-TTY", setup)
}

// downloadPrograms does nothing: every service runs in a container.
func (m *Manager) downloadPrograms(context.Context) error { return nil }

func (m *Manager) replacePrograms(context.Context) error { return nil }

func (m *Manager) stopPrograms(context.Context) error { return nil }

// announceImport does nothing, because Jellyfin sees new files at once.
func (c clients) announceImport(context.Context) {}

// addHostChoices does nothing: the units have the usual ports, and FlareSolverr has no address.
func addHostChoices(*config.Config) {}

func solverAddress(config.Config) string { return "http://" + solver.Address }
