package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
	"github.com/theoqueyroux/projpira/internal/config"
)

const holdInterval = 30 * time.Second

// Hold returns once service is idle, which lets systemd stop it. Anything else, including
// a failed check, counts as busy.
func (m *Manager) Hold(ctx context.Context, service string) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	for {
		state, err := activityOf(ctx, configuration, service)
		if err != nil {
			fmt.Fprintf(m.out, "keep %s running, its activity is unknown: %v\n", service, err)
		}
		if err == nil && state.MayStop() {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(holdInterval):
		}
	}
}

// activityOf asks a service what it is doing.
func activityOf(_ context.Context, _ config.Config, service string) (activity.State, error) {
	if service == "prowlarr" { // It only answers requests, and those keep its proxy alive.
		return activity.Idle, nil
	}
	return activity.Unknown, fmt.Errorf("no activity check for %s", service)
}
