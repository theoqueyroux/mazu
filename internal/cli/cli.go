// Package cli maps command line arguments to projpira's operations.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/theoqueyroux/projpira/internal/manage"
)

const usage = `Usage: projpira <command>

  install    set up every service and start listening for its first use
  up         listen for connections and start services on demand
  down       stop every service and stop listening
  status     show each service, its state and its address
  uninstall  remove projpira and keep service configuration
`

// Run executes the command named by args and writes its output to stdout.
func Run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("expected one command\n%s", usage)
	}
	manager, err := manage.New(stdout)
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return manager.Install(ctx)
	case "up":
		return manager.Up(ctx)
	case "down":
		return manager.Down(ctx)
	case "status":
		return manager.Status(ctx)
	case "uninstall":
		return manager.Uninstall(ctx)
	case "release-docker": // Called by projpira-docker.service, not by people.
		return manager.ReleaseDocker(ctx)
	case "help", "-h", "--help":
		_, err := io.WriteString(stdout, usage)
		return err
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}
