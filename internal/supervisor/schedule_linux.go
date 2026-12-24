package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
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

// Schedule sets when to Check service next, or never if next is zero.
func Schedule(ctx context.Context, service string, next time.Time) error {
	unit := checkTimer(service)
	path, err := unitPath(unit)
	if err != nil {
		return err
	}
	if next.IsZero() {
		return unschedule(ctx, unit, path)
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

func unschedule(ctx context.Context, unit, path string) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := systemd.Run(ctx, "disable", "--now", unit); err != nil {
		return err
	}
	return files.Remove(path)
}

func checkTimer(service string) string { return "mazu-" + service + "-check.timer" }

func checkUnit(service string) string { return "mazu-" + service + "-check.service" }

// timers lists the timers that exist now.
func timers() ([]string, error) {
	var timers []string
	for _, service := range stack.Services {
		unit := checkTimer(service.Name)
		path, err := unitPath(unit)
		if err != nil {
			return nil, err
		}
		_, err = os.Stat(path)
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
