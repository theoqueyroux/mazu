package cli

import (
	"context"

	"github.com/theoqueyroux/mazu/internal/manage"
	"github.com/theoqueyroux/mazu/internal/solver"
)

// ownCommands and unitCommands are for the systemd units, so usage leaves them out.
var ownCommands = map[string]command{
	"release-docker": (*manage.Manager).ReleaseDocker,
	"settle":         (*manage.Manager).Settle,
	"gate":           func(_ *manage.Manager, ctx context.Context) error { return solver.Gate(ctx) },
}

// unitCommands act on one service.
var unitCommands = map[string]func(m *manage.Manager, ctx context.Context, service string) error{
	"check": (*manage.Manager).Check,
	"hold":  (*manage.Manager).Hold,
	"knock": (*manage.Manager).Knock,
	"run":   (*manage.Manager).Run,
}
