package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/pira/internal/activity"
	"github.com/theoqueyroux/pira/internal/solver"
	"github.com/theoqueyroux/pira/internal/stack"
	"github.com/theoqueyroux/pira/internal/systemd"
)

const tagInterval = 10 * time.Second

// connectSolver does not fail an install: most indexers work without FlareSolverr. Prowlarr tests
// the connection, which wakes FlareSolverr and needs the Internet.
func (m *Manager) connectSolver(ctx context.Context) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	if err := clients.prowlarr.ConfigureSolver(ctx, "http://"+solver.Address); err != nil {
		fmt.Fprintf(m.out, "Indexers behind Cloudflare will not work yet: connect Prowlarr to "+
			"FlareSolverr: %v\nRun `%s install` again to retry.\n", err, m.command())
	}
	return nil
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
