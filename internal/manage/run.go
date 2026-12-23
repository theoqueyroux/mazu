package manage

import (
	"context"
	"fmt"

	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/media"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	if err := m.checkMedia(service); err != nil {
		return err
	}
	up := []string{"up", "--detach", "--wait", "--no-deps", service}
	if err := m.compose(ctx, nil, up...); err != nil {
		return err
	}
	if err := systemd.NotifyReady(); err != nil {
		return err
	}
	code, err := docker.NewClient().WaitForExit(ctx, stack.Project, service)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s exited on its own with code %d", service, code)
}

// checkMedia catches what the mount unit cannot see, such as another disk in the same place.
func (m *Manager) checkMedia(service string) error {
	if !stack.ByName(service).NeedsMedia {
		return nil
	}
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	return media.CheckMounted(configuration.Media)
}
