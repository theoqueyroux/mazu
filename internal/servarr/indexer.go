package servarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/theoqueyroux/mazu/internal/api"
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

// LimitsGrabs reports whether the user set how many downloads Prowlarr may ask it for.
func (i Indexer) LimitsGrabs() bool {
	return i.entry.field("baseSettings.grabLimit")["value"] != nil
}

// Access is who a site takes: everybody, or only members. Empty means either.
type Access string

// The kinds of Access. A site that is open for members at times counts as private.
const (
	OnlyPublic  Access = "public"
	OnlyPrivate Access = "private"
)

// PrivacyWord says who the site takes, in the words of Prowlarr's own pages.
func (i Indexer) PrivacyWord() string {
	if i.Privacy == "semiPrivate" {
		return "semi-private"
	}
	return i.Privacy
}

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
		settings = append(settings, Setting{name, CleanText(label)})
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
		Name: CleanText(text("name")), Description: CleanText(text("description")),
		Language: text("language"), Privacy: text("privacy"), Enabled: enabled,
	}
}

// ErrAlreadyAdded means that Prowlarr has the indexer.
var ErrAlreadyAdded = errors.New("this indexer is there already")

// NeedsSolver reports whether Cloudflare protects the site, which makes each search slow.
func (i Indexer) NeedsSolver() bool { return len(i.entry.field(needsSolver)) > 0 }

// AddIndexer tests an available indexer, with the values of its Settings by name, saves it and
// returns its ID. It stays off until ShareIndexer, which has to follow.
func (p *Prowlarr) AddIndexer(
	ctx context.Context, indexer Indexer, account map[string]string,
) (int, error) {
	added, err := p.AddedIndexers(ctx)
	if err != nil {
		return 0, err
	}
	method, path, entry := http.MethodPost, "/indexer", indexer.entry
	index := slices.IndexFunc(added, func(i Indexer) bool {
		return i.Definition == indexer.Definition
	})
	if index >= 0 {
		if added[index].Enabled {
			return 0, ErrAlreadyAdded
		}
		// The user turned it off, or a kill came before ShareIndexer.
		entry = added[index].entry
		method, path = http.MethodPut, fmt.Sprintf("/indexer/%d?forceSave=true", added[index].ID)
	} else if err := p.prepare(ctx, entry); err != nil {
		return 0, err
	}
	for name, value := range account {
		entry.field(name)["value"] = value
	}
	if err := p.TestIndexer(ctx, Indexer{entry: entry}); err != nil {
		return 0, err
	}
	entry["enable"] = false
	var saved struct{ ID int }
	err = p.api.Do(ctx, method, path, entry, &saved)
	return saved.ID, err
}

// prepare fills in what the template of an indexer leaves open.
func (p *Prowlarr) prepare(ctx context.Context, entry providerEntry) error {
	var profiles []struct{ ID int }
	if err := p.api.Get(ctx, "/appprofile", &profiles); err != nil {
		return err
	}
	if len(profiles) == 0 {
		return errors.New("no sync profile exists in Prowlarr")
	}
	entry["appProfileId"] = profiles[0].ID
	if addresses, _ := entry["indexerUrls"].([]any); len(addresses) > 0 {
		entry.field("baseUrl")["value"] = addresses[0]
	}
	if len(entry.field(needsSolver)) > 0 {
		tag, err := p.tag(ctx, solverTag)
		if err != nil {
			return err
		}
		entry["tags"] = []int{tag}
	}
	return nil
}

// SiteNotFoundError means that the DNS did not find the site of an indexer.
type SiteNotFoundError struct{ Host string }

func (e *SiteNotFoundError) Error() string { return "the DNS did not find " + e.Host }

// RefusedError means that an indexer did not pass Prowlarr's test.
type RefusedError struct {
	// Missing are the labels of the settings that must not be empty, if that is why.
	Missing []Untrusted
	cause   error
}

func (e *RefusedError) Error() string { return "it did not pass the test of Prowlarr" }

func (e *RefusedError) Unwrap() error { return e.cause }

// missing returns the settings that Prowlarr wants. Its other complaints can hold an address with a
// key in it.
func (i Indexer) missing(answer string) []Untrusted {
	var complaints []struct{ PropertyName, ErrorMessage string }
	if json.Unmarshal([]byte(answer), &complaints) != nil {
		return nil
	}
	var missing []Untrusted
	for _, setting := range i.Settings() {
		for _, c := range complaints {
			if strings.EqualFold(c.PropertyName, setting.Name) &&
				strings.HasSuffix(c.ErrorMessage, " must not be empty.") {
				missing = append(missing, setting.Label)
				break
			}
		}
	}
	return missing
}

// TestIndexer makes Prowlarr search the site.
func (p *Prowlarr) TestIndexer(ctx context.Context, indexer Indexer) error {
	err := p.api.Do(ctx, http.MethodPost, "/indexer/test", indexer.entry, nil)
	status, ok := errors.AsType[*api.StatusError](err)
	if !ok || status.Code != http.StatusBadRequest {
		return err
	}
	refused := &RefusedError{indexer.missing(status.Body), err}
	if !slices.ContainsFunc(nameFailures, func(failure string) bool {
		return strings.Contains(status.Body, failure)
	}) {
		return refused
	}
	address, _ := indexer.entry.field("baseUrl")["value"].(string)
	site, parseErr := url.Parse(address)
	if parseErr != nil || site.Host == "" {
		return refused
	}
	return &SiteNotFoundError{site.Host}
}

// nameFailures is what the system in Prowlarr's container says when it cannot resolve a name.
// Prowlarr passes that text on, and no code.
var nameFailures = []string{
	"Name or service not known", "Name does not resolve", "Resource temporarily unavailable",
}

// RemoveIndexer takes it out of Prowlarr, and out of Sonarr and Radarr, which must be awake.
func (p *Prowlarr) RemoveIndexer(ctx context.Context, indexer Indexer) error {
	path := "/indexer/" + strconv.Itoa(indexer.ID)
	if err := p.api.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return err
	}
	return p.SyncIndexers(ctx)
}

// FilterIndexers returns those that mention text and have the access, by name.
func FilterIndexers(indexers []Indexer, text string, access Access) []Indexer {
	text = strings.ToLower(text)
	var found []Indexer
	for _, i := range indexers {
		if access != "" && i.Public() != (access == OnlyPublic) {
			continue
		}
		about := strings.Join([]string{
			i.Definition, string(i.Name), string(i.Description), i.Language,
		}, " ")
		if strings.Contains(strings.ToLower(about), text) {
			found = append(found, i)
		}
	}
	slices.SortStableFunc(found, func(a, b Indexer) int {
		return strings.Compare(strings.ToLower(a.Definition), strings.ToLower(b.Definition))
	})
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
