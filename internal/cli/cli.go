// Package cli maps command line arguments to pira's operations.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/theoqueyroux/pira/internal/api"
	"github.com/theoqueyroux/pira/internal/manage"
	"github.com/theoqueyroux/pira/internal/solver"
)

const usage = `Usage: pira <command>

  install    set up every service and choose its login: install [--media <path>]
             --tailscale  publish Jellyfin on your tailnet
             --requests   with it, also Radarr and Sonarr, to use pira without AI
             --lan        open Jellyfin to your local network
             A rerun repairs, changes the login and keeps these options;
             =false after one turns it off, such as --lan=false.
  update     move every service to its newest version
  up         listen for connections and start services on demand
  down       stop every service and stop listening
  status     show each service, its state and its address
  quality    show the best quality and size to download, or set it: quality 1080p 15GB
  indexer    manage where to look for releases:
             search <text>, add <name>, list, test <name>, remove <name>
  mcp        let an AI assistant search and download, over standard input and output
  uninstall  remove pira and everything it made except your downloads and videos
             --all        delete those too
`

type command func(m *manage.Manager, ctx context.Context) error

var commands = map[string]command{
	"up":     (*manage.Manager).Up,
	"down":   (*manage.Manager).Down,
	"status": (*manage.Manager).Status,
	"mcp":    (*manage.Manager).MCP,
	"update": (*manage.Manager).Update,

	"release-docker": (*manage.Manager).ReleaseDocker, // For pira-docker.service.
}

// unitCommands act on one service for the systemd units, so usage leaves them out.
var unitCommands = map[string]func(m *manage.Manager, ctx context.Context, service string) error{
	"check": (*manage.Manager).Check,
	"hold":  (*manage.Manager).Hold,
	"knock": (*manage.Manager).Knock,
	"run":   (*manage.Manager).Run,
}

// Run executes the command named by args and writes its output to stdout.
func Run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "--help"}, args[0]) {
		_, err := io.WriteString(stdout, usage)
		return err
	}
	// In a container, where there is nothing to manage.
	if slices.Equal(args, []string{"relay"}) {
		return solver.Relay(ctx, stdout)
	}
	if slices.Equal(args, []string{"gate"}) {
		return solver.Gate(ctx)
	}
	manager, err := manage.New(stdout)
	if err != nil {
		return err
	}
	if run, ok := unitCommands[args[0]]; ok && len(args) == 2 {
		return run(manager, ctx, args[1])
	}
	if args[0] == "install" {
		return withAnswer(install(ctx, manager, args[1:]))
	}
	if args[0] == "uninstall" {
		return withAnswer(uninstall(ctx, manager, args[1:]))
	}
	if args[0] == "quality" {
		return withAnswer(manager.Quality(ctx, args[1:]))
	}
	if args[0] == "indexer" {
		return withAnswer(manager.Indexer(ctx, args[1:]))
	}
	run, ok := commands[args[0]]
	if !ok || len(args) != 1 {
		return fmt.Errorf("unknown command %q\n%s", args, usage)
	}
	return withAnswer(run(manager, ctx))
}

func install(ctx context.Context, manager *manage.Manager, args []string) error {
	var options manage.InstallOptions
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.StringVar(&options.Media, "media", "", "directory for downloads and videos")
	flags.BoolFunc("tailscale", "publish Jellyfin on your tailnet",
		choice(&options.Tailscale))
	flags.BoolFunc("requests", "with --tailscale, publish Radarr and Sonarr too",
		choice(&options.Requests))
	flags.BoolFunc("lan", "open Jellyfin to your local network", choice(&options.LAN))
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("install: unexpected argument %q", flags.Arg(0))
	}
	return manager.Install(ctx, options)
}

func uninstall(ctx context.Context, manager *manage.Manager, args []string) error {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	all := flags.Bool("all", false, "delete every download and video too")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("uninstall: unexpected argument %q", flags.Arg(0))
	}
	return manager.Uninstall(ctx, *all)
}

// choice stores a flag that was given, so that nil means it was not.
func choice(target **bool) func(string) error {
	return func(text string) error {
		value, err := strconv.ParseBool(text)
		*target = &value
		return err
	}
}

// withAnswer adds what the service said, for a person to read. Commands of units leave it out,
// because it can repeat a secret and what they print is kept in the journal.
func withAnswer(err error) error {
	if status, ok := errors.AsType[*api.StatusError](err); ok && status.Body != "" {
		return fmt.Errorf("%w\nit answered: %q", err, status.Body)
	}
	return err
}
