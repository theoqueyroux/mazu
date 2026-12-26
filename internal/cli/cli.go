// Package cli maps command line arguments to mazu's operations.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/theoqueyroux/mazu/internal/manage"
	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/releases"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/solver"
	"github.com/theoqueyroux/mazu/internal/style"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

type command func(m *manage.Manager, ctx context.Context) error

var commands = map[string]command{
	"up":     (*manage.Manager).Up,
	"down":   (*manage.Manager).Down,
	"status": (*manage.Manager).Status,
	"mcp":    (*manage.Manager).MCP,
}

// updateCommands are the steps of an update that a new version does for the one before it. Both
// know them by these names, so the names have to stay. Usage leaves them out.
var updateCommands = map[string]command{
	manage.SetUpCommand:    (*manage.Manager).SetUpUpdate,
	manage.ServicesCommand: (*manage.Manager).UpdateServices,
}

// Run executes the command named by args and writes its output to stdout.
func Run(ctx context.Context, args []string, stdout io.Writer) error {
	if text := helpFor(args); text != "" {
		_, err := io.WriteString(stdout, text)
		return err
	}
	// In a container, where there is nothing to manage.
	if slices.Equal(args, []string{"relay"}) {
		return solver.Relay(ctx, stdout)
	}
	manager, err := manage.New(stdout)
	if err != nil {
		return err
	}
	if run, ok := unitCommands[args[0]]; ok && len(args) == 2 {
		return run(manager, ctx, args[1])
	}
	if args[0] != "mcp" { // There, an assistant writes to standard input.
		defer terminal.Hush(stdout)()
	}
	if args[0] == "install" {
		return install(ctx, manager, args[1:])
	}
	if args[0] == "uninstall" {
		return uninstall(ctx, manager, args[1:])
	}
	if args[0] == "get" {
		return get(ctx, manager, args[1:])
	}
	if args[0] == "ls" {
		return list(ctx, manager, args[1:])
	}
	if args[0] == "cancel" {
		return cancel(ctx, manager, args[1:])
	}
	if args[0] == "delete" {
		return remove(ctx, manager, args[1:])
	}
	if args[0] == "subtitles" {
		return subtitles(ctx, manager, args[1:])
	}
	if args[0] == "seed" {
		return seed(ctx, manager, args[1:])
	}
	if args[0] == "indexer" {
		return indexer(ctx, manager, args[1:])
	}
	if args[0] == "update" {
		return update(ctx, manager, args[1:])
	}
	if run, ok := updateCommands[args[0]]; ok && len(args) == 1 {
		return run(manager, ctx)
	}
	if run, ok := ownCommands[args[0]]; ok && len(args) == 1 {
		return run(manager, ctx)
	}
	run, ok := commands[args[0]]
	if !ok {
		if args[0] == "help" {
			args = args[1:]
		}
		if args[0] == "indexers" {
			return unknown(args[0], "mazu indexer --help")
		}
		return unknown(args[0], "mazu --help")
	}
	if len(args) > 1 {
		return wrong(args[0], fmt.Sprintf("unexpected argument %q", args[1]))
	}
	return run(manager, ctx)
}

func install(ctx context.Context, manager *manage.Manager, args []string) error {
	var options manage.InstallOptions
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.StringVar(&options.Media, "media", "", "")
	flags.BoolFunc("tailscale", "", choice(&options.Tailscale))
	flags.BoolFunc("requests", "", choice(&options.Requests))
	flags.BoolFunc("lan", "", choice(&options.LAN))
	flags.BoolVar(&options.Login, "login", false, "")
	if err := parse(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return wrong(flags.Name(), fmt.Sprintf("unexpected argument %q", flags.Arg(0)))
	}
	return manager.Install(ctx, options)
}

func get(ctx context.Context, manager *manage.Manager, args []string) error {
	var order mcp.Order
	flags := flag.NewFlagSet("get", flag.ContinueOnError)
	flags.StringVar(&order.Quality, "quality", "", "")
	flags.StringVar(&order.Audio, "audio", "", "")
	flags.StringVar(&order.Subtitles, "subtitles", "", "")
	flags.Func("season", "", func(text string) error {
		number, err := strconv.Atoi(text)
		if err != nil {
			return errors.New("--season takes a number")
		}
		order.Season = &number
		return nil
	})
	flags.Func("episodes", "", func(text string) error {
		for part := range strings.SplitSeq(text, ",") {
			number, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				return errors.New("--episodes takes numbers, such as 1,2")
			}
			order.Episodes = append(order.Episodes, number)
		}
		return nil
	})
	var err error
	if order.Text, err = parseTitle(flags, args); err != nil {
		return err
	}
	if order.Text == "" {
		return errors.New("get: name a film or series, such as: " +
			`mazu get "His Girl Friday" --quality 1080p`)
	}
	return manager.Get(ctx, order)
}

func list(ctx context.Context, manager *manage.Manager, args []string) error {
	flags := flag.NewFlagSet("ls", flag.ContinueOnError)
	follow := flags.Bool("follow", false, "")
	text, err := parseTitle(flags, args)
	if err != nil {
		return err
	}
	if *follow {
		return manager.Watch(ctx, text)
	}
	return manager.List(ctx, text)
}

func cancel(ctx context.Context, manager *manage.Manager, args []string) error {
	text, err := parseTitle(flag.NewFlagSet("cancel", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if text == "" {
		return errors.New("cancel: name a download, as `mazu ls` shows it, such as: " +
			`mazu cancel "His Girl Friday"`)
	}
	return manager.Cancel(ctx, text)
}

func remove(ctx context.Context, manager *manage.Manager, args []string) error {
	text, err := parseTitle(flag.NewFlagSet("delete", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if text == "" {
		return errors.New("delete: name a film or series of the library, such as: " +
			`mazu delete "His Girl Friday"`)
	}
	return manager.Delete(ctx, text)
}

func subtitles(ctx context.Context, manager *manage.Manager, args []string) error {
	var add, remove []string
	collect := func(languages *[]string) func(string) error {
		return func(text string) error {
			*languages = append(*languages, text)
			return nil
		}
	}
	flags := flag.NewFlagSet("subtitles", flag.ContinueOnError)
	flags.Func("add", "", collect(&add))
	flags.Func("remove", "", collect(&remove))
	replace := flags.String("replace", "", "")
	season, episode := flags.Int("season", -1, ""), flags.Int("episode", -1, "")
	text, err := parseTitle(flags, args)
	if err != nil {
		return err
	}
	if text == "" {
		return errors.New("subtitles: name a film or series, such as: " +
			`mazu subtitles "His Girl Friday" --add French`)
	}
	if *replace != "" {
		if len(add)+len(remove) > 0 {
			return wrong(flags.Name(), "use --replace without --add and --remove")
		}
		order := mcp.Replacement{Text: text, Language: *replace}
		if *season >= 0 {
			order.Season = season
		}
		if *episode >= 0 {
			order.Episode = episode
		}
		return manager.ReplaceSubtitles(ctx, order)
	}
	if *season >= 0 || *episode >= 0 {
		return wrong(flags.Name(), "--season and --episode only go with --replace")
	}
	return manager.Subtitles(ctx, mcp.SubtitleOrder{
		Text: text, Add: strings.Join(add, ", "), Remove: strings.Join(remove, ", "),
	})
}

func indexer(ctx context.Context, manager *manage.Manager, args []string) error {
	if len(args) == 0 || args[0] != "search" {
		return manager.Indexer(ctx, args)
	}
	flags := flag.NewFlagSet("indexer", flag.ContinueOnError)
	public, private := flags.Bool("public", false, ""), flags.Bool("private", false, "")
	text, err := parseTitle(flags, args[1:])
	if err != nil {
		return err
	}
	var access servarr.Access
	switch {
	case *public && *private:
		return wrong(flags.Name(), "use --public or --private, or neither to see all")
	case *public:
		access = servarr.OnlyPublic
	case *private:
		access = servarr.OnlyPrivate
	}
	return manager.SearchIndexers(ctx, text, access)
}

func seed(ctx context.Context, manager *manage.Manager, args []string) error {
	switch {
	case len(args) == 0:
		return manager.ShowSeeding(ctx)
	case len(args) == 1 && (args[0] == "on" || args[0] == "off"):
		return manager.SetSeeding(ctx, args[0] == "on")
	}
	return wrong("seed", "use on, off or nothing")
}

func update(ctx context.Context, manager *manage.Manager, args []string) error {
	switch {
	case len(args) == 0:
		return manager.Update(ctx, false)
	case len(args) == 1 && args[0] == releases.Development:
		return manager.Update(ctx, true)
	}
	return wrong("update", "use dev or nothing")
}

func uninstall(ctx context.Context, manager *manage.Manager, args []string) error {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	all := flags.Bool("all", false, "")
	if err := parse(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return wrong(flags.Name(), fmt.Sprintf("unexpected argument %q", flags.Arg(0)))
	}
	return manager.Uninstall(ctx, *all)
}

// parseTitle also returns the words that are no options. A title can stand before the options,
// where flag stops, and does not need quotes.
func parseTitle(flags *flag.FlagSet, args []string) (string, error) {
	var words []string
	for {
		if err := parse(flags, args); err != nil {
			return "", err
		}
		if flags.NArg() == 0 {
			return strings.TrimSpace(strings.Join(words, " ")), nil
		}
		words, args = append(words, flags.Arg(0)), flags.Args()[1:]
	}
}

var notBoolean = regexp.MustCompile(`(?s)^invalid boolean value .* for -(\S+): `)

// parse reads the options of a command, which help describes, and names a wrong one just once.
func parse(flags *flag.FlagSet, args []string) error {
	flags.SetOutput(io.Discard)
	err := flags.Parse(args)
	if err == nil {
		return nil
	}
	text := err.Error()
	if name, ok := strings.CutPrefix(text, "flag provided but not defined: -"); ok {
		text = "unknown option --" + name
	} else if name, ok := strings.CutPrefix(text, "flag needs an argument: -"); ok {
		text = "--" + name + " needs a value"
	} else if parts := notBoolean.FindStringSubmatch(text); parts != nil {
		text = "--" + parts[1] + " takes true or false"
	} else if strings.HasPrefix(text, "invalid value ") {
		text = text[strings.LastIndex(text, ": ")+2:] // What the option itself said.
	}
	return wrong(flags.Name(), text)
}

// wrong tells what the user mistyped and where the command is explained.
func wrong(command, text string) error {
	return fmt.Errorf("%s: %s\n%smazu %s --help", command, text, style.Label("try"), command)
}

func unknown(command, help string) error {
	return fmt.Errorf("unknown command %q\n%s%s", command, style.Label("try"), help)
}

// choice stores a flag that was given, so that nil means it was not.
func choice(target **bool) func(string) error {
	return func(text string) error {
		value, err := strconv.ParseBool(text)
		*target = &value
		return err
	}
}
