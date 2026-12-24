package manage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

var errIndexerUsage = errors.New("indexer: use search <text>, add <name>, list, test <name> or " +
	"remove <name>\ntry         mazu indexer --help")

// Indexer manages the sites that Prowlarr searches for Sonarr and Radarr.
func (m *Manager) Indexer(ctx context.Context, args []string) error {
	if len(args) == 0 || (len(args) == 1) != (args[0] == "list") {
		return errIndexerUsage
	}
	name := strings.Join(args[1:], " ")
	awake := []string{"prowlarr"}
	var run func(context.Context, clients, string) error
	switch args[0] {
	case "search":
		run = m.searchIndexers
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

func (m *Manager) searchIndexers(ctx context.Context, clients clients, text string) error {
	available, err := clients.prowlarr.AvailableIndexers(ctx)
	if err != nil {
		return err
	}
	found := servarr.FilterIndexers(available, text)
	if len(found) == 0 {
		_, err := fmt.Fprintln(m.out, "Prowlarr knows no such indexer.")
		return err
	}
	if err := m.printIndexers(found); err != nil {
		return err
	}
	fmt.Fprintln(m.out)
	m.printFact("next", underHome(m.command())+" indexer add <name>  with a name from the list")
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
	return m.printIndexers(added)
}

func (m *Manager) printIndexers(indexers []servarr.Indexer) error {
	table := tabwriter.NewWriter(m.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "NAME\tACCOUNT\tLANGUAGE\tDESCRIPTION")
	for _, indexer := range indexers {
		account := "needed"
		if indexer.Public() {
			account = "no"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n",
			indexer.Definition, account, indexer.Language, indexer.Description)
	}
	return table.Flush()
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
	_, err = fmt.Fprintf(m.out, "\n%s works\n\nsearched by   %s\n",
		indexer.Name, strings.ToLower(strings.Join(users, ", ")))
	return err
}

func (m *Manager) askAccount(
	ctx context.Context, indexer servarr.Indexer,
) (map[string]string, error) {
	settings := indexer.Settings()
	if len(settings) == 0 {
		return nil, nil
	}
	fmt.Fprintf(m.out, "%s needs your account there. What you type stays hidden; "+
		"press Enter to skip what you do not have.\n", indexer.Name)
	account := map[string]string{}
	prompt := newPrompt(m.out)
	for _, setting := range settings {
		answer, err := prompt.askSecret(ctx, string(setting.Label))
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
	_, err = fmt.Fprintf(m.out, "%s works.\n", indexer.Name)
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
	_, err = fmt.Fprintf(m.out, "%s is removed.\n", indexer.Name)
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

// explainTest says what the user can do about a site that the DNS does not find.
func (m *Manager) explainTest(
	indexer servarr.Indexer, outcome, command string, err error,
) error {
	err = fmt.Errorf("%s %s: %w", indexer.Name, outcome, err)
	if _, ok := errors.AsType[*servarr.SiteNotFoundError](err); !ok {
		return err
	}
	return fmt.Errorf("%w\n\ncheck       the DNS of this machine or of the router\n"+
		"try again   %s indexer %s %s", err, m.command(), command, indexer.Definition)
}
