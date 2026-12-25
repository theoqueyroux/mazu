package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const holdInterval = 5 * time.Second

// Hold returns once service is idle, which lets the supervisor stop it. Anything else, including
// a failed check, counts as busy.
func (m *Manager) Hold(ctx context.Context, service string) error {
	for {
		clients, err := m.waitIdle(ctx, service)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if err := m.prepareSleep(ctx, clients, service); err != nil {
			return err
		}
		// Work that began meanwhile found this unit running, so nothing else waits for it.
		if state, err := clients.readiness(ctx, service); err == nil && state.MayStop() {
			return nil
		}
	}
}

// waitIdle returns when service is idle or ctx ends.
func (m *Manager) waitIdle(ctx context.Context, service string) (clients, error) {
	clients, err := m.clients()
	if err != nil {
		return clients, err
	}
	downloads := downloadWatch{category: service}
	for {
		state, err := clients.readiness(ctx, service)
		if err == nil && state.MayStop() {
			return clients, nil
		}
		if err == nil {
			err = downloads.look(ctx, clients)
		}
		if err != nil {
			fmt.Fprintf(m.out, "keep %s running, its activity is unknown: %v\n", service, err)
		}
		if !pause(ctx, holdInterval) {
			return clients, nil
		}
		if err != nil { // The login may have changed.
			if clients, err = m.clients(); err != nil {
				return clients, err
			}
		}
	}
}

func (m *Manager) prepareSleep(ctx context.Context, clients clients, service string) error {
	if err := clients.letGoOfImported(ctx, service); err != nil {
		return err
	}
	if err := clients.startSubtitleSearch(ctx, service); err != nil {
		return err
	}
	if err := clients.holdBusyNeeds(ctx, service); err != nil {
		return err
	}
	if checker, ok := clients.checker(service); ok {
		return m.schedule(ctx, service, checker)
	}
	return nil
}

// holdBusyNeeds keeps up what started only because service needs it, and found work since.
func (c clients) holdBusyNeeds(ctx context.Context, service string) error {
	for _, need := range stack.ByName(service).Needs {
		if state, err := c.readiness(ctx, need); err == nil && state.MayStop() {
			continue
		}
		if err := supervisor.KeepWhileBusy(ctx, need); err != nil {
			return err
		}
	}
	return nil
}
