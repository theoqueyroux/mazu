package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/projpira/internal/systemd"
)

const holdInterval = 5 * time.Second

// Hold returns once service is idle, which lets systemd stop it. Anything else, including
// a failed check, counts as busy.
func (m *Manager) Hold(ctx context.Context, service string) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	downloads := clients.downloadWatch(service)
	for !m.mayStop(ctx, clients, service) {
		downloads.refresh(ctx, m.out)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(holdInterval):
		}
	}
	if downloads.imported {
		// Bazarr wakes Sonarr and Radarr again, so it must not hold up their stop.
		err := systemd.Run(ctx, "start", "--no-block", "projpira-bazarr-check.service")
		if err != nil {
			return err
		}
	}
	if checker, ok := clients.checker(service); ok {
		return m.schedule(ctx, service, checker)
	}
	return nil
}

func (m *Manager) mayStop(ctx context.Context, clients clients, service string) bool {
	state, err := clients.activity(ctx, service)
	if err != nil {
		fmt.Fprintf(m.out, "keep %s running, its activity is unknown: %v\n", service, err)
	}
	return err == nil && state.MayStop()
}
