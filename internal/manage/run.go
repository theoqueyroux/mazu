package manage

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/media"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// startExtension is what a start gets after it waited, like TimeoutStartSec in the unit.
const startExtension = 3 * time.Minute

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	if err := m.checkMedia(service); err != nil {
		return err
	}
	if err := m.startAlone(ctx, service); err != nil {
		return err
	}
	if err := systemd.NotifyReady(); err != nil {
		return err
	}
	go m.syncIndexers(ctx, service)
	code, err := docker.NewClient().WaitForExit(ctx, stack.Project, service)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s exited on its own with code %d", service, code)
}

// syncIndexers must not keep service from running, since it can work with the indexers it has.
func (m *Manager) syncIndexers(ctx context.Context, service string) {
	clients, err := m.clients()
	if err == nil {
		err = clients.syncIndexers(ctx, service)
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(m.out, "%s may miss new indexers: %v\n", service, err)
	}
}

// startAlone waits for an update of service that is under way and then starts its container.
func (m *Manager) startAlone(ctx context.Context, service string) error {
	lock, err := lockService(ctx, service, func() error {
		return systemd.NotifyWaiting(startExtension)
	})
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := m.checkRestored(service); err != nil {
		return err
	}
	up := []string{"up", "--detach", "--wait", "--no-deps", service}
	if err := m.compose(ctx, nil, up...); err != nil {
		return err
	}
	return m.confirm(service)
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

// Knock opens and closes one connection to the proxy of service.
func (m *Manager) Knock(ctx context.Context, service string) error {
	var dialer net.Dialer
	address := fmt.Sprintf("127.0.0.1:%d", stack.ByName(service).Port)
	connection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return connection.Close()
}
