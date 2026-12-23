package manage

import (
	"context"
	"fmt"
	"time"
)

const holdInterval = 5 * time.Second

// Hold returns once service is idle, which lets systemd stop it. Anything else, including
// a failed check, counts as busy.
func (m *Manager) Hold(ctx context.Context, service string) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	downloads := downloadWatch{category: service}
	for {
		state, err := clients.activity(ctx, service)
		if err == nil && state.MayStop() {
			break
		}
		if err == nil {
			err = downloads.look(ctx, clients)
		}
		if err != nil {
			fmt.Fprintf(m.out, "keep %s running, its activity is unknown: %v\n", service, err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(holdInterval):
		}
		if err != nil { // The login may have changed.
			if clients, err = m.clients(); err != nil {
				return err
			}
		}
	}
	if err := clients.startSubtitleSearch(ctx, service); err != nil {
		return err
	}
	if checker, ok := clients.checker(service); ok {
		return m.schedule(ctx, service, checker)
	}
	return nil
}
