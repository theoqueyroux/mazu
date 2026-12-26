package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

var errIndexerUsage = errors.New("indexer: use search [<text>], add <name>, list, " +
	"test <name> or remove <name>\n" + style.Label("try") + "mazu indexer --help")

// Indexer manages the sites that Prowlarr searches for Sonarr and Radarr. SearchIndexers finds
// those that can be added.
func (m *Manager) Indexer(ctx context.Context, args []string) error {
	if len(args) == 0 || (len(args) == 1) != (args[0] == "list") {
		return errIndexerUsage
	}
	name := strings.Join(args[1:], " ")
	awake := []string{"prowlarr"}
	var run func(context.Context, clients, string) error
	switch args[0] {
	case "list":
		run = m.listIndexers
	case "test":
		run = m.testIndexer
	case "add", "remove":
		run = m.addIndexer
		if args[0] == "remove" {
			run = m.removeIndexer
		}
		awake = append(awake, "sonarr", "radarr")
	default:
		return errIndexerUsage
	}
	clients, err := m.clients()
	if err != nil {
		return err
	}
	return m.whileAwake(ctx, func() error { return run(ctx, clients, name) }, awake...)
}

// SearchIndexers shows those that can be added and mention text, or without text all: hundreds.
func (m *Manager) SearchIndexers(ctx context.Context, text string, access servarr.Access) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	err = m.whileAwake(ctx, func() error {
		return m.searchIndexers(ctx, clients, text, access)
	}, "prowlarr")
	if err != nil && ctx.Err() != nil {
		return errors.New("interrupted") // Whatever it cut off is no cause.
	}
	return err
}

func (m *Manager) searchIndexers(
	ctx context.Context, clients clients, text string, access servarr.Access,
) error {
	available, err := clients.prowlarr.AvailableIndexers(ctx)
	if err != nil {
		return err
	}
	found := servarr.FilterIndexers(available, text, access)
	if len(found) == 0 {
		_, err := fmt.Fprintln(m.out, "prowlarr knows no such indexer")
		return err
	}
	if err := m.printIndexers(found, text != ""); err != nil {
		return err
	}
	fmt.Fprintln(m.out)
	mazu := underHome(m.command())
	if text != "" {
		m.printFact("next", mazu+" indexer add <name>  with a name from the list")
		return nil
	}
	fmt.Fprintf(m.out, "%d indexers that you can add\n\n", len(found))
	m.printSteps([][2]string{
		{mazu + " indexer search <text>", "first: narrow the list down"},
		{mazu + " indexer add <name>", "then: add one with its name"},
	})
	return nil
}

func (m *Manager) listIndexers(ctx context.Context, clients clients, _ string) error {
	added, err := clients.prowlarr.AddedIndexers(ctx)
	if err != nil {
		return err
	}
	if len(added) == 0 {
		fmt.Fprint(m.out, "no indexer yet\n\n")
		m.printSteps(indexerSteps(underHome(m.command())))
		return nil
	}
	return m.printIndexers(added, true)
}

func (m *Manager) printIndexers(indexers []servarr.Indexer, describe bool) error {
	heading := []string{"name", "language", "access"}
	if describe {
		heading = append(heading, "description")
	}
	var rows [][]string
	for _, indexer := range indexers {
		row := []string{indexer.Definition, indexer.Language, indexer.PrivacyWord()}
		if describe {
			row = append(row, string(indexer.Description))
		}
		rows = append(rows, row)
	}
	_, err := io.WriteString(m.out, style.Table(heading, rows))
	return err
}

func (m *Manager) addIndexer(ctx context.Context, clients clients, name string) error {
	available, err := clients.prowlarr.AvailableIndexers(ctx)
	if err != nil {
		return err
	}
	indexer, err := servarr.FindIndexer(available, name)
	if err != nil {
		return fmt.Errorf("%w; `mazu indexer search <text>` lists what Prowlarr knows", err)
	}
	account, err := m.askAccount(ctx, indexer)
	if err != nil {
		return err
	}
	fmt.Fprintf(m.out, "testing %s\n", indexer.Name)
	if indexer.NeedsSolver() {
		fmt.Fprintln(m.out, "cloudflare protects the site, so this can take a minute")
	}
	id, err := clients.prowlarr.AddIndexer(ctx, indexer, account)
	if err != nil {
		return m.explainTest(indexer, "was not added", "add", err)
	}
	users, err := servarr.ShareIndexer(ctx, clients.prowlarr, clients.sonarr, clients.radarr, id)
	if err != nil {
		return fmt.Errorf("%s is in Prowlarr, but may be missing elsewhere: %w", indexer.Name, err)
	}
	if len(users) == 0 {
		return fmt.Errorf("%s is in Prowlarr, but Sonarr and Radarr did not take it; "+
			"it may have neither films nor series", indexer.Name)
	}
	if _, err := fmt.Fprintf(m.out, "\n%s works\n\n%s", indexer.Name,
		style.Fact("searched by", strings.ToLower(strings.Join(users, ", ")))); err != nil {
		return err
	}
	if !indexer.Public() && !clients.seeding {
		m.printFact("seeding", "off, and private sites can suspend accounts that do not seed")
		m.printFact("next", underHome(m.command())+" seed on")
	}
	return nil
}

func (m *Manager) askAccount(
	ctx context.Context, indexer servarr.Indexer,
) (map[string]string, error) {
	settings := indexer.Settings()
	if len(settings) == 0 {
		return nil, nil
	}
	fmt.Fprintf(m.out, "%s needs your account; what you type stays hidden, "+
		"and enter skips what you do not have\n", indexer.Name)
	account := map[string]string{}
	prompt := newPrompt(m.out)
	for _, setting := range settings {
		answer, err := prompt.askSecret(ctx, strings.ToLower(string(setting.Label)))
		if err != nil {
			return nil, err
		}
		if answer != "" {
			account[setting.Name] = answer
		}
	}
	return account, nil
}

func (m *Manager) testIndexer(ctx context.Context, clients clients, name string) error {
	indexer, err := findAdded(ctx, clients, name)
	if err != nil {
		return err
	}
	if err := clients.prowlarr.TestIndexer(ctx, indexer); err != nil {
		return m.explainTest(indexer, "does not work now", "test", err)
	}
	_, err = fmt.Fprintf(m.out, "%s works\n", indexer.Name)
	return err
}

func (m *Manager) removeIndexer(ctx context.Context, clients clients, name string) error {
	indexer, err := findAdded(ctx, clients, name)
	if err != nil {
		return err
	}
	if err := clients.prowlarr.RemoveIndexer(ctx, indexer); err != nil {
		return err
	}
	_, err = fmt.Fprintf(m.out, "%s is removed\n", indexer.Name)
	return err
}

func findAdded(ctx context.Context, clients clients, name string) (servarr.Indexer, error) {
	added, err := clients.prowlarr.AddedIndexers(ctx)
	if err != nil {
		return servarr.Indexer{}, err
	}
	indexer, err := servarr.FindIndexer(added, name)
	if err != nil {
		return indexer, fmt.Errorf("%w; `mazu indexer list` shows those that you added", err)
	}
	return indexer, nil
}

// explainTest says what the user can do about it. What Prowlarr answered can hold their account.
func (m *Manager) explainTest(
	indexer servarr.Indexer, outcome, command string, err error,
) error {
	again := style.Label("try again") + fmt.Sprintf("%s indexer %s %s",
		underHome(m.command()), command, indexer.Definition)
	if refused, ok := errors.AsType[*servarr.RefusedError](err); ok {
		text := fmt.Sprintf("%s %s\n\n", indexer.Name, outcome)
		width := 0
		for _, label := range refused.Missing {
			width = max(width, utf8.RuneCountInString(string(label))+2)
		}
		for _, label := range refused.Missing {
			name := fmt.Sprintf("%-*s", width, strings.ToLower(string(label)))
			text += style.Fact(name, "must not be empty")
		}
		if len(refused.Missing) == 0 {
			text += style.Fact("why", "the site is down or blocked here, or it refuses the account") +
				style.Fact("details", "in the log of prowlarr; `mazu status` shows its address")
		}
		return errors.New(text + again)
	}
	err = fmt.Errorf("%s %s: %w", indexer.Name, outcome, err)
	if _, ok := errors.AsType[*servarr.SiteNotFoundError](err); !ok {
		return err
	}
	return fmt.Errorf("%w\n\n%s%s", err,
		style.Fact("check", "the DNS of this machine or of the router"), again)
}
