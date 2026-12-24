package manage

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// startExtension is what a start gets after it waited, like TimeoutStartSec in the unit.
const startExtension = 3 * time.Minute

// Run starts the container of service and stays until it exits, so that systemd sees a
// crash. It returns nil when ctx ends; the unit then stops the container.
func (m *Manager) Run(ctx context.Context, service string) error {
	if err := m.startAlone(ctx, service, func() error {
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
	code, err := m.waitForExit(ctx, service)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s exited on its own with code %d", service, code)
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
