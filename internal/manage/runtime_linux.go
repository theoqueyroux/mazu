package manage

import (
	"context"
	"errors"

	"github.com/theoqueyroux/mazu/internal/stack"
)

func (m *Manager) runtime(service string) runtime { return container{m, stack.ByName(service)} }

var errGone = errors.New("the daemon is gone")

// dockerIsGone is never sure here: systemd stops the services before the daemon.
func dockerIsGone(context.Context) bool { return false }
