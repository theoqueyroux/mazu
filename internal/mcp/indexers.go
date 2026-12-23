package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/mazu/internal/api"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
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
	Search string `json:"search,omitempty" jsonschema:"omit to list those that the user added"`
}

type indexersOutput struct {
	Indexers []indexer `json:"indexers"`
	Omitted  int       `json:"omitted,omitempty" jsonschema:"search for something narrower"`
}

type indexerInput struct {
	ID string `json:"id" jsonschema:"id from indexers"`
}

type addIndexerInput struct {
	indexerInput
	Confirm *consent `json:"confirm,omitempty" jsonschema:"only after the user agreed"`
}

type testOutput struct {
	Works bool `json:"works"`
}

func (s *server) indexers(ctx context.Context, in indexersInput) (indexersOutput, error) {
	done, err := s.wake(ctx, "prowlarr")
	if err != nil {
		return indexersOutput{}, err
	}
	defer done()
	list := s.Prowlarr.AddedIndexers
	if in.Search != "" {
		list = s.Prowlarr.AvailableIndexers
	}
	found, err := list(ctx)
	if err != nil {
		return indexersOutput{}, failed("prowlarr", "list indexers", err)
	}
	found = servarr.FilterIndexers(found, in.Search)
	shown := found[:min(len(found), maxIndexers)]
	out := indexersOutput{Indexers: []indexer{}, Omitted: len(found) - len(shown)}
	for _, i := range shown {
		out.Indexers = append(out.Indexers, indexer{
			ID: i.Definition, Language: i.Language, NeedsAccount: !i.Public(),
			Name: i.Name, Description: i.Description,
		})
	}
	return out, nil
}

func (s *server) testIndexer(ctx context.Context, in indexerInput) (testOutput, error) {
	done, err := s.wake(ctx, "prowlarr")
	if err != nil {
		return testOutput{}, err
	}
	defer done()
	found, err := s.findIndexer(ctx, s.Prowlarr.AddedIndexers, in.ID)
	if err != nil {
		return testOutput{}, err
	}
	err = s.Prowlarr.TestIndexer(ctx, found)
	if refused(err) {
		return testOutput{Works: false}, nil
	}
	if err != nil {
		return testOutput{}, failed("prowlarr", "test the indexer", err)
	}
	return testOutput{Works: true}, nil
}

func (s *server) addIndexer(
	ctx context.Context, request *mcp.CallToolRequest, in addIndexerInput,
) (*mcp.CallToolResult, changeOutput, error) {
	// Adding finishes even if the client leaves: it can take longer than clients wait.
	s.starting.Add(1)
	defer s.starting.Done()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexerTimeout)
	defer cancel()
	done, err := s.wakeEach(ctx, "prowlarr", "radarr", "sonarr")
	if err != nil {
		return nil, changeOutput{}, err
	}
	defer done()
	found, err := s.findIndexer(ctx, s.Prowlarr.AvailableIndexers, in.ID)
	if err != nil {
		return nil, changeOutput{}, err
	}
	if !found.Public() {
		return nil, changeOutput{}, problem(fmt.Sprintf("this indexer needs the user's account. "+
			"Never ask for it here; the user runs this in a terminal on the server: "+
			"mazu indexer add %q", found.Definition))
	}
	text := fmt.Sprintf(
		"Add the indexer %q, so that Radarr and Sonarr search it?", found.Definition)
	if result, out, err := s.agree(request, text, map[string]any{}, in.Confirm); err != nil {
		return result, out, unsettled(err)
	}
	id, err := s.Prowlarr.AddIndexer(ctx, found, nil)
	if errors.Is(err, servarr.ErrAlreadyAdded) {
		return nil, changeOutput{}, problem("the user has this indexer already")
	}
	if refused(err) {
		return nil, changeOutput{}, problem("the site did not pass Prowlarr's test, so it was not " +
			"added; it may be down or blocked here. To see why, the user can run on the server: " +
			"mazu indexer add " + found.Definition)
	}
	if err != nil {
		return nil, changeOutput{}, failed("prowlarr", "add the indexer", err)
	}
	users, err := servarr.ShareIndexer(ctx, s.Prowlarr, s.Sonarr, s.Radarr, id)
	if err != nil {
		return nil, changeOutput{}, failed("prowlarr", "share the new indexer", err)
	}
	if len(users) == 0 {
		return nil, changeOutput{}, problem("Prowlarr has the indexer now, but neither Radarr nor " +
			"Sonarr took it; it may have neither films nor series")
	}
	return nil, changeOutput{
		State:  changed,
		Result: "The indexer works. These search it now: " + strings.Join(users, ", ") + ".",
	}, nil
}

func (s *server) findIndexer(
	ctx context.Context, list func(context.Context) ([]servarr.Indexer, error), id string,
) (servarr.Indexer, error) {
	known, err := list(ctx)
	if err != nil {
		return servarr.Indexer{}, failed("prowlarr", "list indexers", err)
	}
	found, err := servarr.FindIndexer(known, id)
	if err != nil {
		return found, problem("no indexer has this id; the tool indexers gives the right one")
	}
	return found, nil
}

// refused reports whether Prowlarr's own test failed.
func refused(err error) bool {
	status, ok := errors.AsType[*api.StatusError](err)
	return ok && status.Code == http.StatusBadRequest
}
