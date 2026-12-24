package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	// fewSeeders often means a download that never ends.
	fewSeeders = 5
	// listingAge is how long Radarr and Sonarr remember the releases that they listed.
	listingAge = 30 * time.Minute
)

type release struct {
	Quality    string   `json:"quality"`
	SizeBytes  int64    `json:"size_bytes"`
	Size       string   `json:"size"`
	Seeders    int      `json:"seeders"`
	Languages  []string `json:"languages"`
	Episodes   []int    `json:"episodes,omitempty"`
	FullSeason bool     `json:"full_season,omitempty"`

	Warnings []string `json:"warnings,omitempty" jsonschema:"tell the user"`

	Name       servarr.Untrusted   `json:"untrusted_name"`
	Indexer    servarr.Untrusted   `json:"untrusted_indexer"`
	Rejections []servarr.Untrusted `json:"untrusted_rejections,omitempty"`
}

// listing is what the indexers had for a title.
type listing struct {
	title  title
	offers []offer
	at     time.Time
}

// list asks the indexers, which the service must be awake for.
func (s *server) list(
	ctx context.Context, from catalog, wanted target,
) (_ listing, err error) {
	if err := s.checkIndexers(ctx, from); err != nil {
		return listing{}, err
	}
	opened, err := from.open(ctx, wanted)
	defer func() {
		if err != nil {
			s.forget(ctx, from, proposal{wanted: wanted, title: opened})
		}
	}()
	if errors.Is(err, servarr.ErrNoTitle) {
		return listing{}, problem("nothing has this id; search gives the right one")
	}
	if err != nil {
		return listing{}, failed(from.service(), "add the title to the library", err)
	}
	// This also refreshes the queue: a release that just left it would still be rejected for being
	// there. A search takes a minute, so it does not start for what the user has.
	taken, err := from.taken(ctx, opened)
	if err != nil {
		return listing{}, failed(from.service(), "check what the library has", err)
	}
	episodes := opened.episodes
	if wanted.kind == film {
		episodes = []int{0}
	}
	if len(episodes) > 0 && !slices.ContainsFunc(episodes, func(n int) bool {
		return taken[n] == ""
	}) {
		return listing{}, checkFree(offer{episodes: episodes}, taken)
	}
	restore, err := from.AcceptAnyQuality(ctx, opened.id)
	if err != nil {
		return listing{}, failed(from.service(), "prepare the search", err)
	}
	offers, err := from.offers(ctx, opened)
	restoring := restore()
	if err != nil {
		return listing{}, failed(from.service(), "ask the indexers", err)
	}
	if restoring != nil {
		return listing{}, failed(from.service(), "restore the quality of the title", restoring)
	}
	slices.SortStableFunc(offers, func(a, b offer) int {
		return min(len(a.Rejections), 1) - min(len(b.Rejections), 1)
	})
	found := listing{title: opened, offers: offers, at: time.Now()}
	s.listings.Store(wanted, found)
	return found, nil
}

func (s *server) checkIndexers(ctx context.Context, from catalog) error {
	count, err := from.Indexers(ctx)
	if err != nil {
		return failed(from.service(), "list its indexers", err)
	}
	if count > 0 {
		return nil
	}
	count, err = s.Prowlarr.Indexers(ctx)
	if err != nil {
		return failed("prowlarr", "list its indexers", err)
	}
	if count == 0 {
		return problem("Prowlarr has no indexer yet, so there is nowhere to look for releases. The " +
			"user has to pick one. `mazu indexer search <text>` and `mazu indexer add <name>` find and " +
			"add it, and so do the tools indexers and add_indexer")
	}
	if err := s.Prowlarr.SyncIndexers(ctx); err != nil {
		return failed("prowlarr", "share its indexers", err)
	}
	return nil
}

func describeAll(offers []offer) []release {
	releases := make([]release, len(offers))
	for i, o := range offers {
		releases[i] = o.describe()
	}
	return releases
}

func (o offer) describe() release {
	languages := make([]string, len(o.Languages))
	for i, language := range o.Languages {
		languages[i] = language.Name
	}
	return release{
		Quality: o.Quality.Name, SizeBytes: o.Size, Size: formatSize(o.Size),
		Seeders: o.Seeders, Languages: languages,
		Episodes: o.Release.Episodes, FullSeason: o.FullSeason,
		Name: o.Title, Indexer: clean(o.Indexer), Rejections: o.Rejections,
		Warnings: o.warnings(),
	}
}

func (o offer) warnings() []string {
	var warnings []string
	if o.Seeders < fewSeeders {
		warnings = append(warnings, fmt.Sprintf(
			"only %d seeders, so it can be slow or never finish", o.Seeders))
	}
	return warnings
}

func clean(text string) servarr.Untrusted {
	var cleaned servarr.Untrusted
	cleaned.UnmarshalText([]byte(text)) // Never fails.
	return cleaned
}

func formatSize(bytes int64) string {
	if bytes < 1e6 {
		return fmt.Sprintf("%d kB", bytes/1e3)
	}
	if bytes < 1e9 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}
