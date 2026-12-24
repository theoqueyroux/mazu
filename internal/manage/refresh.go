package manage

import (
	"context"
	"errors"
	"fmt"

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
		staleService, err := m.runtime(s.Name).isStale(ctx)
		if err != nil {
			return err
		}
		staleListener, err := supervisor.StaleListener(ctx, s.Name)
		if err != nil {
			return err
		}
		if !staleService && !staleListener {
			continue
		}
		err = m.whileStopped(ctx, clients, s.Name, func() error {
			if !staleListener {
				return nil
			}
			return supervisor.Relisten(ctx, s.Name, true)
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
