package mcp

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	maxMatches  = 10
	maxOverview = 150
)

type searchInput struct {
	Text string `json:"text" jsonschema:"title to look for"`
	Kind kind   `json:"kind,omitempty"`
}

type searchOutput struct {
	Matches  []match  `json:"matches"`
	Problems []string `json:"problems,omitempty" jsonschema:"why part of the search failed"`
}

type match struct {
	Kind     kind     `json:"kind"`
	ID       int      `json:"id" jsonschema:"for download, with the same kind"`
	Year     int      `json:"year,omitempty"`
	Library  presence `json:"library" jsonschema:"added: known there, but without video"`
	Seasons  []int    `json:"seasons,omitempty" jsonschema:"season 0 holds specials"`
	Present  []season `json:"seasons_present,omitempty" jsonschema:"what the user has"`
	Followed bool     `json:"followed,omitempty" jsonschema:"Sonarr gets new episodes"`

	Title    servarr.Untrusted `json:"untrusted_title"`
	Overview servarr.Untrusted `json:"untrusted_overview,omitempty"`

	kept servarr.Choice // The quality of a series in the library.
}

// presence is what the library has of a title.
type presence string

const (
	isAbsent  presence = "no"
	isAdded   presence = "added"
	isComing  presence = "downloading"
	isPresent presence = "has_video"
)

// season is one that has videos or gets some.
type season struct {
	Number      int  `json:"season"`
	Videos      int  `json:"videos"`
	Episodes    int  `json:"episodes" jsonschema:"includes those that have not aired"`
	Downloading bool `json:"downloading,omitempty"`
}

func (s *server) search(ctx context.Context, in searchInput) (searchOutput, error) {
	if strings.TrimSpace(in.Text) == "" {
		return searchOutput{}, problem("text is empty; give a title to look for")
	}
	kinds := []kind{film, series}
	if in.Kind != "" {
		kinds = []kind{in.Kind}
	}
	matches := make([][]match, len(kinds))
	failures := make([]error, len(kinds))
	var group sync.WaitGroup
	for i, wanted := range kinds {
		group.Go(func() { matches[i], failures[i] = s.find(ctx, s.catalogs[wanted], in.Text) })
	}
	group.Wait()
	out := searchOutput{Matches: slices.Concat(matches...)}
	for _, failure := range failures {
		if failure != nil {
			out.Problems = append(out.Problems, failure.Error())
		}
	}
	if len(out.Problems) == len(kinds) {
		return searchOutput{}, problem(strings.Join(slices.Compact(out.Problems), "\n"))
	}
	return out, nil
}

func (s *server) find(ctx context.Context, from catalog, text string) ([]match, error) {
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return nil, err
	}
	defer done()
	matches, err := from.find(ctx, text)
	if err != nil {
		return nil, failed(from.service(), "search", err)
	}
	for _, m := range matches {
		s.matches.Store(target{kind: m.Kind, id: m.ID}, m)
	}
	return matches, nil
}

func shorten(text servarr.Untrusted) servarr.Untrusted {
	runes := []rune(text)
	if len(runes) <= maxOverview {
		return text
	}
	return servarr.Untrusted(runes[:maxOverview]) + "…"
}
