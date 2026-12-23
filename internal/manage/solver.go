package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/mazu/internal/activity"
	"github.com/theoqueyroux/mazu/internal/solver"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

const tagInterval = 10 * time.Second

// connectSolver returns why indexers behind Cloudflare will not work, or "". That does not fail an
// install, since most indexers need no FlareSolverr. Prowlarr tests the connection before it saves
// it, which wakes FlareSolverr and needs the Internet.
func (m *Manager) connectSolver(ctx context.Context) string {
	clients, err := m.clients()
	if err == nil {
		err = clients.prowlarr.ConfigureSolver(ctx, "http://"+solver.Address)
	}
	if err == nil {
		return ""
	}
	return fmt.Sprintf("\nFlareSolverr is NOT connected, so indexers behind Cloudflare will not "+
		"work:\n%v\nTo try again, run `%s install`.\n", err, m.command())
}

// tagIndexers runs while Prowlarr does, because the user adds indexers there at any time.
func (m *Manager) tagIndexers(ctx context.Context) {
	failed := false
	for {
		clients, err := m.clients()
		if err == nil {
			err = clients.prowlarr.TagIndexers(ctx)
		}
		if err != nil && !failed && ctx.Err() == nil {
			fmt.Fprintf(m.out, "new indexers may miss FlareSolverr: %v\n", err)
		}
		failed = err != nil
		if !pause(ctx, tagInterval) {
			return
		}
	}
}

// solverActivity asks for the gate, which runs exactly while FlareSolverr is in use.
func solverActivity(ctx context.Context) (activity.State, error) {
	units, err := systemd.Show(ctx, stack.ByName("flaresolverr").Proxy())
	if err != nil {
		return activity.Unknown, err
	}
	if units[0].ActiveState == "inactive" || units[0].ActiveState == "failed" {
		return activity.Idle, nil
	}
	return activity.Busy, nil
}
