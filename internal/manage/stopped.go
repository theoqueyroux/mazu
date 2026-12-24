package manage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const (
	activityTimeout = 30 * time.Second
)

var errBusy = errors.New("it is in use")

// whileStopped runs step while nothing else can start the service, or returns errBusy if that
// would interrupt it. Connections made in the meantime wait. A service that was running
// starts again; one that was asleep goes back to sleep.
func (m *Manager) whileStopped(
	ctx context.Context, clients clients, service string, step func() error,
) error {
	lock, err := lockService(ctx, service, func() error { return nil })
	if err != nil {
		return err
	}
	defer lock.Close()
	running, err := isRunning(ctx, service)
	if err != nil {
		return err
	}
	cleanup := context.WithoutCancel(ctx)
	if !running {
		return errors.Join(step(), m.compose(cleanup, nil, "stop", service))
	}
	if err := m.checkIdle(ctx, clients, service); err != nil {
		return err
	}
	err = m.stop(cleanup, service)
	if err == nil {
		err = step()
	}
	// The unit takes over the container, and stops it if nothing needs it any more.
	return errors.Join(err, lock.Close(),
		supervisor.Start(cleanup, service))
}

func isRunning(ctx context.Context, service string) (bool, error) {
	containers, err := docker.NewClient().Containers(ctx, stack.Project, service)
	return len(containers) > 0 && containers[0].Running(), err
}

func (m *Manager) checkIdle(ctx context.Context, clients clients, service string) error {
	if service == "jellyfin" {
		// It does not know of a player that streams the original file without reporting it.
		if state, err := proxyActivity(ctx, service); err != nil || !state.MayStop() {
			return errors.Join(errBusy, err)
		}
	}
	update, err := m.loadPending()
	if err != nil {
		return err
	}
	unproven := update != nil && update.Service == service
	ctx, cancel := context.WithTimeout(ctx, activityTimeout)
	defer cancel()
	ask := clients.activity
	if unproven {
		ask = clients.ownActivity // A download of another service proves nothing about this one.
	}
	state, err := ask(ctx, service)
	if err != nil && unproven {
		return nil // Nothing can use a new version that does not even answer.
	}
	if err != nil {
		return fmt.Errorf("%w, or at least did not say that it is idle: %w", errBusy, err)
	}
	if !state.MayStop() {
		return errBusy
	}
	return nil
}

// stop ends service, whoever uses it. Whatever starts it then
// waits for the lock.
func (m *Manager) stop(ctx context.Context, service string) error {
	err := supervisor.Stop(ctx, service)
	if err != nil {
		return err
	}
	// Only does something for a container that an interrupted update left running.
	return m.compose(ctx, nil, "stop", service)
}
