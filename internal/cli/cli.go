// Package cli maps command line arguments to projpira's operations.
package cli

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/theoqueyroux/projpira/internal/manage"
)

const usage = `Usage: projpira <command>

  install    set up every service and start listening for its first use
  up         listen for connections and start services on demand
  down       stop every service and stop listening
  status     show each service, its state and its address
  uninstall  remove projpira and keep service configuration
`

type command func(m *manage.Manager, ctx context.Context) error

var commands = map[string]command{
	"install":   (*manage.Manager).Install,
	"up":        (*manage.Manager).Up,
	"down":      (*manage.Manager).Down,
	"status":    (*manage.Manager).Status,
	"uninstall": (*manage.Manager).Uninstall,
}

// Run executes the command named by args and writes its output to stdout.
func Run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
		_, err := io.WriteString(stdout, usage)
		return err
	}
	manager, err := manage.New(stdout)
	if err != nil {
		return err
	}
	switch { // These two are for the systemd units, so usage leaves them out.
	case args[0] == "run" && len(args) == 2:
		return manager.Run(ctx, args[1])
	case args[0] == "release-docker":
		return manager.ReleaseDocker(ctx)
	}
	run, ok := commands[args[0]]
	if !ok || len(args) != 1 {
		return fmt.Errorf("unknown command %q\n%s", args, usage)
	}
	return run(manager, ctx)
}
