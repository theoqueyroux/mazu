package servarr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Indexer is a site that Prowlarr can search, whether or not the user added it.
type Indexer struct {
	entry providerEntry
	// ID is zero when the user has not added it.
	ID          int
	Definition  string // Names it for mazu's commands.
	Name        Untrusted
	Description Untrusted
	Language    string
	Privacy     string
	Enabled     bool
}

// Setting is something that the user has to know about their account at an indexer.
type Setting struct {
	Name  string
	Label Untrusted
}

// Public reports whether the indexer works without an account.
func (i Indexer) Public() bool { return i.Privacy == "public" }

// Matches reports whether the user means this indexer by name.
func (i Indexer) Matches(name string) bool {
	return strings.EqualFold(i.Definition, name) || strings.EqualFold(string(i.Name), name)
}

// Settings lists what an account needs, or nothing for a public indexer.
func (i Indexer) Settings() []Setting {
	if i.Public() {
		return nil
	}
	var settings []Setting
	for _, field := range i.entry.allFields() {
		kind, value := field["type"], field["value"]
		if kind != "textbox" && kind != "password" || value != nil && value != "" ||
			field["hidden"] == "hidden" {
			continue
		}
		name, _ := field["name"].(string)
		label, _ := field["label"].(string)
		settings = append(settings, Setting{name, cleanText(label)})
	}
	return settings
}

// AvailableIndexers lists the torrent sites that Prowlarr knows. It leaves out the entries that
// take any address.
func (p *Prowlarr) AvailableIndexers(ctx context.Context) ([]Indexer, error) {
	return p.indexers(ctx, "/indexer/schema", func(entry providerEntry) bool {
		return entry["protocol"] == "torrent" && entry.field("baseUrl")["type"] == "select"
	})
}

// AddedIndexers lists those that the user added.
func (p *Prowlarr) AddedIndexers(ctx context.Context) ([]Indexer, error) {
	return p.indexers(ctx, "/indexer", func(providerEntry) bool { return true })
}

func (p *Prowlarr) indexers(
	ctx context.Context, path string, include func(providerEntry) bool,
) ([]Indexer, error) {
	var entries []providerEntry
	if err := p.api.Get(ctx, path, &entries); err != nil {
		return nil, err
	}
	var indexers []Indexer
	for _, entry := range entries {
		if include(entry) {
			indexers = append(indexers, entry.indexer())
		}
	}
	return indexers, nil
}

func (e providerEntry) indexer() Indexer {
	text := func(key string) string {
		value, _ := e[key].(string)
		return value
	}
	id, _ := e["id"].(float64)
	enabled, _ := e["enable"].(bool)
	return Indexer{
		entry: e, ID: int(id), Definition: text("definitionName"),
		Name: cleanText(text("name")), Description: cleanText(text("description")),
		Language: text("language"), Privacy: text("privacy"), Enabled: enabled,
	}
}

// ErrAlreadyAdded means that Prowlarr has the indexer.
var ErrAlreadyAdded = errors.New("this indexer is there already")

// AddIndexer saves an available indexer, with the values of its Settings by name, and returns
// its ID. Prowlarr tests it first, which can take a minute with FlareSolverr.
func (p *Prowlarr) AddIndexer(
	ctx context.Context, indexer Indexer, account map[string]string,
) (int, error) {
	added, err := p.AddedIndexers(ctx)
	if err != nil {
		return 0, err
	}
	if slices.ContainsFunc(added, func(i Indexer) bool {
		return i.Definition == indexer.Definition
	}) {
		return 0, ErrAlreadyAdded
	}
	var profiles []struct{ ID int }
	if err := p.api.Get(ctx, "/appprofile", &profiles); err != nil {
		return 0, err
	}
	if len(profiles) == 0 {
		return 0, errors.New("no sync profile exists in Prowlarr")
	}
	entry := indexer.entry
	entry["enable"], entry["appProfileId"] = true, profiles[0].ID
	if addresses, _ := entry["indexerUrls"].([]any); len(addresses) > 0 {
		entry.field("baseUrl")["value"] = addresses[0]
	}
	for name, value := range account {
		entry.field(name)["value"] = value
	}
	if len(entry.field(needsSolver)) > 0 {
		tag, err := p.tag(ctx, solverTag)
		if err != nil {
			return 0, err
		}
		entry["tags"] = []int{tag}
	}
	var created struct{ ID int }
	err = p.api.Do(ctx, http.MethodPost, "/indexer", entry, &created)
	return created.ID, err
}

// TestIndexer makes Prowlarr search the site.
func (p *Prowlarr) TestIndexer(ctx context.Context, indexer Indexer) error {
	return p.api.Do(ctx, http.MethodPost, "/indexer/test", indexer.entry, nil)
}

// RemoveIndexer takes it out of Prowlarr, and out of Sonarr and Radarr, which must be awake.
func (p *Prowlarr) RemoveIndexer(ctx context.Context, indexer Indexer) error {
	path := "/indexer/" + strconv.Itoa(indexer.ID)
	if err := p.api.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return err
	}
	return p.SyncIndexers(ctx)
}

// Searches reports whether Sonarr or Radarr got the indexer with this ID in Prowlarr.
func (l *library) Searches(ctx context.Context, id int) (bool, error) {
	var entries []providerEntry
	if err := l.api.Get(ctx, "/indexer", &entries); err != nil {
		return false, err
	}
	return slices.ContainsFunc(entries, func(entry providerEntry) bool {
		address, _ := entry.field("baseUrl")["value"].(string)
		return strings.TrimSuffix(address, "/") == fmt.Sprintf("%s/%d", prowlarrAddress, id)
	}), nil
}

func cleanText(text string) Untrusted {
	var cleaned Untrusted
	cleaned.UnmarshalText([]byte(text)) // Never fails.
	return cleaned
}

// FilterIndexers returns those that mention text.
func FilterIndexers(indexers []Indexer, text string) []Indexer {
	text = strings.ToLower(text)
	var found []Indexer
	for _, i := range indexers {
		about := strings.Join([]string{
			i.Definition, string(i.Name), string(i.Description), i.Language,
		}, " ")
		if strings.Contains(strings.ToLower(about), text) {
			found = append(found, i)
		}
	}
	return found
}

// ErrNoIndexer means that no indexer has the name.
var ErrNoIndexer = errors.New("no indexer has this name")

// FindIndexer returns the one with this name.
func FindIndexer(indexers []Indexer, name string) (Indexer, error) {
	for _, indexer := range indexers {
		if indexer.Matches(name) {
			return indexer, nil
		}
	}
	return Indexer{}, ErrNoIndexer
}

// ShareIndexer returns the names of those that got the indexer. Each takes only what has its kind
// of video. All three must be awake.
func ShareIndexer(
	ctx context.Context, prowlarr *Prowlarr, sonarr *Sonarr, radarr *Radarr, id int,
) ([]string, error) {
	if err := prowlarr.SyncIndexers(ctx); err != nil {
		return nil, err
	}
	films, err := radarr.Searches(ctx, id)
	if err != nil {
		return nil, err
	}
	series, err := sonarr.Searches(ctx, id)
	if err != nil {
		return nil, err
	}
	var users []string
	if films {
		users = append(users, "Radarr")
	}
	if series {
		users = append(users, "Sonarr")
	}
	return users, nil
}
