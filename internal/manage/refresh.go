package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// refresh stops the services that still run or listen as an earlier version of the files
// said, so that they start again from the new ones. A service in use does so when it is done.
func (m *Manager) refresh(ctx context.Context) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	for _, s := range stack.Services {
		staleContainer, err := m.hasStaleContainer(ctx, s.Name)
		if err != nil {
			return err
		}
		staleSocket, err := m.hasStaleSocket(ctx, s)
		if err != nil {
			return err
		}
		if !staleContainer && !staleSocket {
			continue
		}
		err = m.whileStopped(ctx, clients, s.Name, func() error {
			if !staleSocket {
				return nil
			}
			return systemd.Run(ctx, "restart", s.Socket())
		})
		if errors.Is(err, errBusy) {
			fmt.Fprintf(m.out, "%s keeps running as it was: %v\n", s.Name, err)
			if staleSocket {
				fmt.Fprintln(m.out, "Run `projpira install` again later to finish its change.")
			}
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// hasStaleContainer only looks at a running container; Compose replaces others as they start.
func (m *Manager) hasStaleContainer(ctx context.Context, service string) (bool, error) {
	containers, err := docker.NewClient().Containers(ctx, stack.Project, service)
	if err != nil || len(containers) == 0 || !containers[0].Running() {
		return false, err
	}
	// Prints the service and its hash.
	output, err := m.docker(ctx, nil, m.composeArgs("config", "--hash", service)...)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(output) != service+" "+containers[0].ConfigHash(), nil
}

// hasStaleSocket reports whether the socket has listened since before its file changed.
func (m *Manager) hasStaleSocket(ctx context.Context, service stack.Service) (bool, error) {
	units, err := systemd.Show(ctx, service.Socket())
	if err != nil {
		return false, err
	}
	file, err := os.Stat(filepath.Join(m.paths.units, service.Socket()))
	if err != nil {
		return false, err
	}
	// systemd rounds down to the second as well.
	changed := file.ModTime().Truncate(time.Second)
	return units[0].ActiveState == "active" && changed.After(units[0].ActiveSince), nil
}
