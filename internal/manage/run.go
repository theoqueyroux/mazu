package manage

import (
	"context"
	"errors"
	"fmt"

	"github.com/theoqueyroux/mazu/internal/api"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// startAlone waits for an update of service that is under way and then starts its container. It
// calls waiting in the meantime.
func (m *Manager) startAlone(ctx context.Context, service string, waiting func() error) error {
	lock, err := lockService(ctx, service, waiting)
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

// checkMedia catches what mount tables cannot tell, such as another disk in the same place.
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

// whileRunning does what service needs for as long as it is up.
func (m *Manager) whileRunning(ctx context.Context, service string) {
	go m.syncIndexers(ctx, service)
	if service == "prowlarr" {
		go m.tagIndexers(ctx)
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
