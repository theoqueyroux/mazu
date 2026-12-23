package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/theoqueyroux/pira/internal/servarr"
)

const (
	maxOptions = 25
	// fewSeeders often means a download that never ends.
	fewSeeders = 5
	// listingAge is how long Radarr and Sonarr remember the releases that they listed.
	listingAge = 30 * time.Minute
)

type titleInput struct {
	Kind   kind `json:"kind"`
	ID     int  `json:"id" jsonschema:"id from search"`
	Season *int `json:"season,omitempty" jsonschema:"required for a series"`
}

func (in titleInput) target() (target, error) {
	if in.Kind == film {
		return target{kind: film, id: in.ID}, nil
	}
	if in.Season == nil {
		return target{}, problem("a series needs a season; search lists the seasons")
	}
	return target{kind: series, id: in.ID, season: *in.Season}, nil
}

type optionsOutput struct {
	Title    servarr.Untrusted `json:"untrusted_title"`
	Year     int               `json:"year,omitempty"`
	Releases []release         `json:"releases" jsonschema:"best first"`
	Omitted  int               `json:"omitted,omitempty" jsonschema:"worse releases left out"`
	Note     string            `json:"note,omitempty"`
}

type release struct {
	ID         string   `json:"release_id" jsonschema:"pass it to download if the user chose this one"`
	Quality    string   `json:"quality"`
	SizeBytes  int64    `json:"size_bytes"`
	Size       string   `json:"size"`
	Seeders    int      `json:"seeders"`
	Languages  []string `json:"languages"`
	Episodes   []int    `json:"episodes,omitempty"`
	FullSeason bool     `json:"full_season,omitempty"`
	Acceptable bool     `json:"acceptable" jsonschema:"within the user's limits"`

	Warnings []string `json:"warnings,omitempty" jsonschema:"tell the user before they choose"`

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

func (s *server) options(ctx context.Context, in titleInput) (optionsOutput, error) {
	wanted, err := in.target()
	if err != nil {
		return optionsOutput{}, err
	}
	from := s.catalogs[wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return optionsOutput{}, err
	}
	defer done()
	found, err := s.list(ctx, from, wanted)
	if err != nil {
		return optionsOutput{}, err
	}
	shown := found.offers[:min(len(found.offers), maxOptions)]
	out := optionsOutput{
		Title: found.title.name, Year: found.title.year,
		Releases: describeAll(shown, s.maxBytes()), Omitted: len(found.offers) - len(shown),
	}
	if len(shown) == 0 {
		out.Note = "No indexer offers this title now. If that is unlikely, check that the " +
			"indexers work in Prowlarr, at " + address("prowlarr") + "."
	}
	return out, nil
}

// list asks the indexers, which the service must be awake for.
func (s *server) list(ctx context.Context, from catalog, wanted target) (listing, error) {
	if err := s.checkIndexers(ctx, from); err != nil {
		return listing{}, err
	}
	opened, err := from.open(ctx, wanted)
	if errors.Is(err, servarr.ErrNoTitle) {
		return listing{}, problem("nothing has this id; search gives the right one")
	}
	if err != nil {
		return listing{}, failed(from.service(), "add the title to the library", err)
	}
	// Releases that just left the queue would still be rejected for being in it.
	if _, err := from.FreshQueue(ctx); err != nil {
		return listing{}, failed(from.service(), "check its downloads", err)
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
		return problem("Prowlarr has no indexer yet, so there is nowhere to look for releases; " +
			"ask the user which one they want and use the tool indexers to find it")
	}
	if err := s.Prowlarr.SyncIndexers(ctx); err != nil {
		return failed("prowlarr", "share its indexers", err)
	}
	return nil
}

func describeAll(offers []offer, limit int64) []release {
	releases := make([]release, len(offers))
	for i, o := range offers {
		releases[i] = o.describe()
		releases[i].Warnings = o.warnings(limit)
	}
	return releases
}

func (o offer) describe() release {
	languages := make([]string, len(o.Languages))
	for i, language := range o.Languages {
		languages[i] = language.Name
	}
	return release{
		ID: o.id(), Quality: o.Quality.Name, SizeBytes: o.Size, Size: formatSize(o.Size),
		Seeders: o.Seeders, Languages: languages,
		Episodes: o.Release.Episodes, FullSeason: o.FullSeason,
		Acceptable: len(o.Rejections) == 0,
		Name:       o.Title, Indexer: clean(o.Indexer), Rejections: o.Rejections,
	}
}

// warnings compares the size of each episode with the limit for a film.
func (o offer) warnings(limit int64) []string {
	var warnings []string
	if o.over(limit) {
		warnings = append(warnings, fmt.Sprintf("%s is over the user's limit of %s",
			formatSize(o.Size), formatSize(limit)))
	}
	if o.Seeders < fewSeeders {
		warnings = append(warnings, fmt.Sprintf(
			"only %d seeders, so it can be slow or never finish", o.Seeders))
	}
	return warnings
}

// over reports whether an episode takes more than limit, unless that is zero.
func (o offer) over(limit int64) bool {
	return limit > 0 && o.Size > limit*int64(len(o.episodes))
}

// maxBytes is zero, for no warning, when the preference cannot be read.
func (s *server) maxBytes() int64 {
	current, err := s.Preference()
	if err != nil {
		return 0
	}
	return current.MaxBytes()
}

// id stands for the GUID, which can be a link that holds the user's key for the indexer.
func (o offer) id() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %s", o.IndexerID, o.GUID))
	return hex.EncodeToString(sum[:8])
}

func clean(text string) servarr.Untrusted {
	var cleaned servarr.Untrusted
	cleaned.UnmarshalText([]byte(text)) // Never fails.
	return cleaned
}

func formatSize(bytes int64) string {
	if bytes < 1e9 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}
