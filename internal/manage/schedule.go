package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// timer wakes a service at one moment, and once a day in case that attempt fails or the
// moment moves. It is deleted when nothing is pending.
const timer = `[Unit]
Description=Next look for what mazu %s is missing

[Timer]
OnCalendar=%s
OnCalendar=daily
Persistent=yes

[Install]
WantedBy=timers.target
`

// checker is a service that has to look for things regularly while it misses some.
type checker interface {
	Check(ctx context.Context) error
	NextCheck(ctx context.Context) (time.Time, error)
}

func (c clients) checker(service string) (checker, bool) {
	switch service {
	case "sonarr":
		return c.sonarr, true
	case "radarr":
		return c.radarr, true
	case "bazarr":
		return c.bazarr, true
	default:
		return nil, false
	}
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
	unit := checkTimer(service)
	path := filepath.Join(m.paths.units, unit)
	if next.IsZero() {
		return m.unschedule(ctx, unit, path)
	}
	when := next.UTC().Format("2006-01-02 15:04:05 UTC")
	if err := files.Write(path, fmt.Appendf(nil, timer, service, when), 0o644); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "enable", unit); err != nil {
		return err
	}
	return systemd.Run(ctx, "restart", unit)
}

func (m *Manager) unschedule(ctx context.Context, unit, path string) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := systemd.Run(ctx, "disable", "--now", unit); err != nil {
		return err
	}
	return files.Remove(path)
}

func checkTimer(service string) string { return "mazu-" + service + "-check.timer" }

// timers lists the timers that exist now.
func (m *Manager) timers() ([]string, error) {
	var timers []string
	for _, service := range stack.Services {
		unit := checkTimer(service.Name)
		_, err := os.Stat(filepath.Join(m.paths.units, unit))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		timers = append(timers, unit)
	}
	return timers, nil
}
