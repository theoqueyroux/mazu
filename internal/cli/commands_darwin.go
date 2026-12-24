package cli

import (
	"context"

	"github.com/theoqueyroux/mazu/internal/manage"
)

// ownCommands are for launchd, so usage leaves them out.
var ownCommands = map[string]command{"agent": (*manage.Manager).Agent}

var unitCommands map[string]func(m *manage.Manager, ctx context.Context, service string) error
