package servarr

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// copyTimeout is for a copy that needs no test, which takes well under a second.
	copyTimeout = 10 * time.Second
	// testedCopyTimeout includes a test by Radarr and one by Sonarr, each through FlareSolverr.
	testedCopyTimeout = 3 * time.Minute
	copyPoll          = 100 * time.Millisecond
)

// ShareIndexer turns on what AddIndexer saved and returns the names of those that search it. Each
// takes only what has its kind of video. All three must be awake.
//
// Prowlarr copies an indexer to Radarr and Sonarr, which test what is on. Behind Cloudflare each
// test takes half a minute, and AddIndexer has just made the same one. So the copies are made while
// the indexer is off and then turned on in bulk, which tests nothing. Prowlarr comes last: it finds
// the copies equal and leaves them alone.
func ShareIndexer(
	ctx context.Context, prowlarr *Prowlarr, sonarr *Sonarr, radarr *Radarr, id int,
) ([]string, error) {
	var added sharedIndexer
	if err := prowlarr.api.Get(ctx, "/indexer/"+strconv.Itoa(id), &added); err != nil {
		return nil, err
	}
	var profile struct{ EnableRss, EnableAutomaticSearch, EnableInteractiveSearch bool }
	path := "/appprofile/" + strconv.Itoa(added.AppProfileID)
	if err := prowlarr.api.Get(ctx, path, &profile); err != nil {
		return nil, err
	}
	var applications []providerEntry
	if err := prowlarr.api.Get(ctx, "/applications", &applications); err != nil {
		return nil, err
	}
	var users []string
	var libraries []*library
	add := func(name string, l *library) {
		if slices.ContainsFunc(applications, func(entry providerEntry) bool {
			return entry["implementation"] == name && added.suits(entry)
		}) {
			users, libraries = append(users, name), append(libraries, l)
		}
	}
	add("Radarr", &radarr.library)
	add("Sonarr", &sonarr.library)
	for _, l := range libraries {
		copied, err := l.waitForCopy(ctx, id, copyTimeout)
		if err != nil {
			return nil, err
		}
		if copied == 0 { // Prowlarr makes it once the indexer is on.
			continue
		}
		if err := l.api.Do(ctx, http.MethodPut, "/indexer/bulk", map[string]any{
			"ids":                     []int{copied},
			"enableRss":               profile.EnableRss,
			"enableAutomaticSearch":   profile.EnableAutomaticSearch,
			"enableInteractiveSearch": profile.EnableInteractiveSearch,
		}, nil); err != nil {
			return nil, err
		}
	}
	if err := prowlarr.api.Do(ctx, http.MethodPut, "/indexer/bulk",
		map[string]any{"ids": []int{id}, "enable": true}, nil); err != nil {
		return nil, err
	}
	for i, l := range libraries {
		copied, err := l.waitForCopy(ctx, id, testedCopyTimeout)
		if err != nil {
			return nil, err
		}
		if copied == 0 {
			return nil, fmt.Errorf("%s did not get it from Prowlarr", users[i])
		}
		if err := l.ExpectOriginal(ctx); err != nil {
			return nil, err
		}
	}
	return users, nil
}

// originalLanguage is the ID that Radarr and Sonarr have for the one that a title was made in.
const originalLanguage = -2

// ExpectOriginal makes the app count on the original language in a release that says "MULTi" and
// another one, such as "MULTi.VFF". Otherwise it takes that for a dub. Prowlarr does not set this
// and keeps it when it updates its copies, but new copies lack it. What the user set stays.
func (l *library) ExpectOriginal(ctx context.Context) error {
	var entries []providerEntry
	if err := l.api.Get(ctx, "/indexer", &entries); err != nil {
		return err
	}
	for _, entry := range entries {
		languages := entry.field("multiLanguages")
		if chosen, _ := languages["value"].([]any); len(languages) == 0 || len(chosen) > 0 {
			continue
		}
		languages["value"] = []int{originalLanguage}
		// Without forceSave, the app searches the site first, which can be slow or down.
		path := fmt.Sprintf("/indexer/%v?forceSave=true", entry["id"])
		if err := l.api.Do(ctx, http.MethodPut, path, entry, nil); err != nil {
			return err
		}
	}
	return nil
}

type sharedIndexer struct {
	AppProfileID int
	Tags         []int
	Capabilities struct {
		Categories                                      []category
		SearchParams, TvSearchParams, MovieSearchParams []string
	}
}

type category struct {
	ID            int
	SubCategories []category
}

// suits reports whether Prowlarr gives the indexer to the application, by Prowlarr's own rules.
func (i sharedIndexer) suits(application providerEntry) bool {
	if application["syncLevel"] == "disabled" {
		return false
	}
	tags, _ := application["tags"].([]any)
	if len(tags) > 0 && !slices.ContainsFunc(tags, func(tag any) bool {
		id, _ := tag.(float64)
		return slices.Contains(i.Tags, int(id))
	}) {
		return false
	}
	search := i.Capabilities.TvSearchParams
	if application["implementation"] == "Radarr" {
		search = i.Capabilities.MovieSearchParams
	}
	if len(search) == 0 && len(i.Capabilities.SearchParams) == 0 {
		return false
	}
	wanted, _ := application.field("syncCategories")["value"].([]any)
	anime, _ := application.field("animeSyncCategories")["value"].([]any)
	wanted = slices.Concat(wanted, anime)
	isWanted := func(c category) bool { return slices.Contains(wanted, any(float64(c.ID))) }
	return slices.ContainsFunc(i.Capabilities.Categories, func(c category) bool {
		return isWanted(c) || slices.ContainsFunc(c.SubCategories, isWanted)
	})
}

// waitForCopy returns the ID that the indexer has here, or 0 if it does not come in time. Prowlarr
// does not tell when it is done, so this has to look repeatedly.
func (l *library) waitForCopy(ctx context.Context, id int, limit time.Duration) (int, error) {
	address := fmt.Sprintf("%s/%d", prowlarrAddress, id)
	for deadline := time.Now().Add(limit); ; {
		var entries []providerEntry
		if err := l.api.Get(ctx, "/indexer", &entries); err != nil {
			return 0, err
		}
		for _, entry := range entries {
			source, _ := entry.field("baseUrl")["value"].(string)
			if strings.TrimSuffix(source, "/") == address {
				return entry.indexer().ID, nil
			}
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(copyPoll):
		}
	}
}
