package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/api"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	// maxIndexers is how many are described; of more, only the ids are told.
	maxIndexers    = 20
	indexerTimeout = 5 * time.Minute
)

type indexer struct {
	ID           string            `json:"id"`
	Language     string            `json:"language"`
	NeedsAccount bool              `json:"needs_account"`
	Name         servarr.Untrusted `json:"untrusted_name"`
	Description  servarr.Untrusted `json:"untrusted_description"`
}

type indexersInput struct {
	Search string `json:"search,omitempty" jsonschema:"text to look for in those that can be added"`
	Access access `json:"access,omitempty" jsonschema:"lists those that can be added"`
}

type indexersOutput struct {
	Indexers []indexer `json:"indexers"`
	Count    int       `json:"count"`
	// IDs is by access, then by language.
	IDs map[string]map[string][]string `json:"ids,omitempty" jsonschema:"instead, if they are many"`
}

// access is which indexers to list of those that can be added.
type access string

const (
	allAccess     access = "all"
	publicAccess  access = "public"
	privateAccess access = "private"
)

type addIndexerInput struct {
	ID     string `json:"id" jsonschema:"id from indexers"`
	Agreed bool   `json:"agreed,omitempty" jsonschema:"only after the user said yes to the question"`
}

type addIndexerOutput struct {
	State    downloadState `json:"state"`
	Question string        `json:"question,omitempty"`
	Next     string        `json:"next,omitempty"`
	Result   string        `json:"result,omitempty"`
}

func (s *server) indexers(ctx context.Context, in indexersInput) (indexersOutput, error) {
	done, err := s.wake(ctx, "prowlarr")
	if err != nil {
		return indexersOutput{}, err
	}
	defer done()
	list := s.Prowlarr.AddedIndexers
	if in.Search != "" || in.Access != "" {
		list = s.Prowlarr.AvailableIndexers
	}
	found, err := list(ctx)
	if err != nil {
		return indexersOutput{}, failed("prowlarr", "list indexers", err)
	}
	found = servarr.FilterIndexers(found, in.Search, map[access]servarr.Access{
		publicAccess: servarr.OnlyPublic, privateAccess: servarr.OnlyPrivate,
	}[in.Access])
	out := indexersOutput{Indexers: []indexer{}, Count: len(found)}
	if len(found) > maxIndexers {
		out.IDs = idsByAccess(found)
		return out, nil
	}
	for _, i := range found {
		out.Indexers = append(out.Indexers, indexer{
			ID: i.Definition, Language: i.Language, NeedsAccount: !i.Public(),
			Name: i.Name, Description: i.Description,
		})
	}
	return out, nil
}

func idsByAccess(indexers []servarr.Indexer) map[string]map[string][]string {
	ids := map[string]map[string][]string{}
	for _, i := range indexers {
		languages := ids[i.PrivacyWord()]
		if languages == nil {
			languages = map[string][]string{}
			ids[i.PrivacyWord()] = languages
		}
		languages[i.Language] = append(languages[i.Language], i.Definition)
	}
	return ids
}

func (s *server) addIndexer(ctx context.Context, in addIndexerInput) (addIndexerOutput, error) {
	// Adding finishes even if the client leaves: it can take longer than clients wait.
	s.starting.Add(1)
	defer s.starting.Done()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexerTimeout)
	defer cancel()
	done, err := s.wakeEach(ctx, "prowlarr", "radarr", "sonarr")
	if err != nil {
		return addIndexerOutput{}, err
	}
	defer done()
	known, err := s.Prowlarr.AvailableIndexers(ctx)
	if err != nil {
		return addIndexerOutput{}, failed("prowlarr", "list indexers", err)
	}
	found, err := servarr.FindIndexer(known, in.ID)
	if err != nil {
		return addIndexerOutput{}, problem("no indexer has this id; the tool indexers gives the " +
			"right one")
	}
	if !found.Public() {
		return addIndexerOutput{}, problem(fmt.Sprintf("this indexer needs the user's account. "+
			"Never ask for it here; the user runs this in a terminal on the server: "+
			"mazu indexer add %q", found.Definition))
	}
	// One yes adds one indexer once, and only after the question about it.
	if _, asked := s.asked.LoadAndDelete(found.Definition); !in.Agreed || !asked {
		s.asked.Store(found.Definition, true)
		return addIndexerOutput{
			State: needsConfirmation,
			Question: fmt.Sprintf(
				"Add the indexer %q, so that Radarr and Sonarr search it?", found.Definition),
			Next: "Nothing was changed. Ask the user this question, with yes and no. " + askYourself +
				" Only if they agree, call again with agreed.",
		}, nil
	}
	id, err := s.Prowlarr.AddIndexer(ctx, found, nil)
	if errors.Is(err, servarr.ErrAlreadyAdded) {
		return addIndexerOutput{}, problem("the user has this indexer already")
	}
	if missing, ok := errors.AsType[*servarr.SiteNotFoundError](err); ok {
		return addIndexerOutput{}, problem("the DNS of the server did not find " + missing.Host +
			", so the indexer was not added; the user can check the DNS of the server or of the " +
			"router, then ask for it again")
	}
	if refused(err) {
		return addIndexerOutput{}, problem("the site did not pass Prowlarr's test, so it was not " +
			"added; it may be down or blocked here. To see why, the user can run on the server: " +
			"mazu indexer add " + found.Definition)
	}
	if err != nil {
		return addIndexerOutput{}, failed("prowlarr", "add the indexer", err)
	}
	users, err := servarr.ShareIndexer(ctx, s.Prowlarr, s.Sonarr, s.Radarr, id)
	if err != nil {
		return addIndexerOutput{}, failed("prowlarr", "share the new indexer", err)
	}
	if len(users) == 0 {
		return addIndexerOutput{}, problem("Prowlarr has the indexer now, but neither Radarr nor " +
			"Sonarr took it; it may have neither films nor series")
	}
	return addIndexerOutput{
		State:  changed,
		Result: "The indexer works. These search it now: " + strings.Join(users, ", ") + ".",
	}, nil
}

// refused reports whether Prowlarr's own test failed.
func refused(err error) bool {
	status, ok := errors.AsType[*api.StatusError](err)
	return ok && status.Code == http.StatusBadRequest
}
