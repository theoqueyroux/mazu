package manage

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// startExtension is what a start gets after it waited, like TimeoutStartSec in the unit.
const startExtension = 3 * time.Minute

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	if err := m.startAlone(ctx, service, false, func() error {
		return systemd.NotifyWaiting(startExtension)
	}); err != nil {
		return err
	}
	if err := m.waitForNeeds(ctx, service); err != nil {
		return err
	}
	if err := systemd.NotifyReady(); err != nil {
		return err
	}
	m.whileRunning(ctx, service)
	how, err := m.runtime(service).waitForExit(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s %s", service, how)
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

// Settle runs after a start of the machine and after `up`. What was being shared goes on.
func (m *Manager) Settle(ctx context.Context) error {
	if !m.isSeeding() {
		return nil
	}
	return supervisor.KeepWhileBusy(ctx, "qbittorrent")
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
