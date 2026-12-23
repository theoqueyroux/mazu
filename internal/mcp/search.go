package mcp

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/theoqueyroux/pira/internal/servarr"
)

const (
	maxMatches  = 10
	maxOverview = 300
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
	Kind      kind              `json:"kind"`
	ID        int               `json:"id" jsonschema:"for download, with the same kind"`
	Year      int               `json:"year,omitempty"`
	InLibrary bool              `json:"in_library" jsonschema:"known there, with or without video"`
	Seasons   []int             `json:"seasons,omitempty" jsonschema:"season 0 holds specials"`
	Title     servarr.Untrusted `json:"untrusted_title"`
	Overview  servarr.Untrusted `json:"untrusted_overview,omitempty"`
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
	matches = matches[:min(len(matches), maxMatches)]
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
