package manage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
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
		staleListener, err := supervisor.StaleListener(ctx, s.Name)
		if err != nil {
			return err
		}
		if !staleContainer && !staleListener {
			continue
		}
		err = m.whileStopped(ctx, clients, s.Name, func() error {
			if !staleListener {
				return nil
			}
			return supervisor.Relisten(ctx, s.Name)
		})
		if errors.Is(err, errBusy) {
			fmt.Fprintf(m.out, "%s keeps running as it was: %v\n", s.Name, err)
			if staleListener {
				fmt.Fprintln(m.out, "Run `mazu install` again later to finish its change.")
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
