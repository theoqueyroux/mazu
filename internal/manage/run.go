package manage

import (
	"context"
	"fmt"

	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	err := m.compose(ctx, "--progress", "quiet", "up", "--detach", "--wait", "--no-deps", service)
	if err != nil {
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
