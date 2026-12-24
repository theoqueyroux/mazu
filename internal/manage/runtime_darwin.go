package manage

import (
	"context"

	"github.com/theoqueyroux/mazu/internal/agent"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/stack"
)

func (m *Manager) runtime(service string) runtime {
	if s := stack.ByName(service); !s.Native() {
		return container{m, s}
	}
	return native{m}
}

var errGone = agent.ErrGone

// dockerIsGone is true once the user has closed Docker Desktop.
func dockerIsGone(ctx context.Context) bool {
	return docker.NewClient().Ping(ctx) != nil && ctx.Err() == nil
}
