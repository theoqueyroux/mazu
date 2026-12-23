// Package cli maps command line arguments to projpira's operations.
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"

	"github.com/theoqueyroux/projpira/internal/manage"
)

const usage = `Usage: projpira <command>

  install    set up every service: install [--media <path>]
  up         listen for connections and start services on demand
  down       stop every service and stop listening
  status     show each service, its state and its address
  uninstall  remove projpira and keep service configuration
`

type command func(m *manage.Manager, ctx context.Context) error

var commands = map[string]command{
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
	switch { // Two are for the systemd units, so usage leaves them out.
	case args[0] == "run" && len(args) == 2:
		return manager.Run(ctx, args[1])
	case args[0] == "install":
		return install(ctx, manager, args[1:])
	case args[0] == "hold" && len(args) == 2:
		return manager.Hold(ctx, args[1])
	case args[0] == "wire":
		return manager.Wire(ctx)
	case args[0] == "release-docker":
		return manager.ReleaseDocker(ctx)
	}
	run, ok := commands[args[0]]
	if !ok || len(args) != 1 {
		return fmt.Errorf("unknown command %q\n%s", args, usage)
	}
	return run(manager, ctx)
}

func install(ctx context.Context, manager *manage.Manager, args []string) error {
	var options manage.InstallOptions
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.StringVar(&options.Media, "media", "", "directory for downloads and videos")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("install: unexpected argument %q", flags.Arg(0))
	}
	return manager.Install(ctx, options)
}
