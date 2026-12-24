package manage

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/theoqueyroux/mazu/internal/api"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// startExtension is what a start gets after it waited, like TimeoutStartSec in the unit.
const startExtension = 3 * time.Minute

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	if err := m.startAlone(ctx, service); err != nil {
		return err
	}
	if err := m.waitForNeeds(ctx, service); err != nil {
		return err
	}
	if err := systemd.NotifyReady(); err != nil {
		return err
	}
	go m.syncIndexers(ctx, service)
	if service == "prowlarr" {
		go m.tagIndexers(ctx)
	}
	code, err := m.waitForExit(ctx, service)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s exited on its own with code %d", service, code)
}

// waitForExit asks again after a failed request, which does not mean that the container is
// gone: returning would stop it. It gives up when Docker itself answers with an error.
func (m *Manager) waitForExit(ctx context.Context, service string) (int, error) {
	for {
		code, err := docker.NewClient().WaitForExit(ctx, stack.Project, service)
		_, refused := errors.AsType[*api.StatusError](err)
		if err == nil || refused || errors.Is(err, docker.ErrNoContainer) {
			return code, err
		}
		fmt.Fprintf(m.out, "lost sight of the %s container, looking again: %v\n", service, err)
		if !pause(ctx, retryInterval) {
			return 0, ctx.Err()
		}
	}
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
	// Checked last, because the lock may take long and the disk can go away meanwhile.
	if err := m.checkMedia(service); err != nil {
		return err
	}
	if err := m.checkRestored(service); err != nil {
		return err
	}
	up := []string{"up", "--detach", "--wait", "--no-deps", service}
	if err := m.compose(ctx, nil, up...); err != nil {
		return err
	}
	return m.confirm(service)
}

// waitForNeeds waits for what started next to service. Like Wants= in its unit, it goes on
// without one that fails.
func (m *Manager) waitForNeeds(ctx context.Context, service string) error {
	needs := stack.ByName(service).Meanwhile
	if len(needs) == 0 {
		return nil
	}
	units := []string{"start", "--job-mode=fail"} // It must not cancel a stop.
	for _, need := range needs {
		units = append(units, stack.ByName(need).Unit())
	}
	for {
		if err := systemd.NotifyWaiting(startExtension); err != nil {
			return err
		}
		// Joins the starts that are under way, which an update may hold up for long.
		attempt, cancel := context.WithTimeout(ctx, startExtension/2)
		err := systemd.Run(attempt, units...)
		late := attempt.Err() != nil
		cancel()
		if err == nil || ctx.Err() != nil {
			return ctx.Err()
		}
		if !late {
			fmt.Fprintf(m.out, "%s goes on without all it needs: %v\n", service, err)
			return nil
		}
	}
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
	return media.CheckMounted(configuration.Media, configuration.MediaID)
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
