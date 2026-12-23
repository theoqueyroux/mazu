package manage

import (
	"context"
	"fmt"
	"time"
)

const holdInterval = 30 * time.Second

// Hold returns once service is idle, which lets systemd stop it. Anything else, including
// a failed check, counts as busy.
func (m *Manager) Hold(ctx context.Context, service string) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	for {
		state, err := clients.activity(ctx, service)
		if err == nil && state.MayStop() {
			return nil
		}
		if err != nil {
			fmt.Fprintf(m.out, "keep %s running, its activity is unknown: %v\n", service, err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(holdInterval):
		}
	}
}
