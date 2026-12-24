package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// checker is a service that has to look for things regularly while it misses some.
type checker interface {
	Check(ctx context.Context) error
	NextCheck(ctx context.Context) (time.Time, error)
}

func (c clients) checker(service string) (checker, bool) {
	if service == "bazarr" {
		return c.bazarr, true
	}
	return c.importer(service)
}

// Check makes a service look for everything it misses.
func (m *Manager) Check(ctx context.Context, service string) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	checker, ok := clients.checker(service)
	if !ok {
		return fmt.Errorf("%s has nothing to look for", service)
	}
	if err := clients.syncIndexers(ctx, service); err != nil {
		return err
	}
	return checker.Check(ctx)
}

// schedule sets the next time to wake service, which must still be awake.
func (m *Manager) schedule(ctx context.Context, service string, checker checker) error {
	next, err := checker.NextCheck(ctx)
	if err != nil {
		return err
	}
	return supervisor.Schedule(ctx, service, next)
}
