package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/theoqueyroux/mazu/internal/bazarr"
)

// subtitles tells whether a title has them in one language.
type subtitles struct {
	Language string    `json:"language"`
	State    foundness `json:"state" jsonschema:"only found means that they are there"`
	Where    string    `json:"where,omitempty" jsonschema:"file, inside the video, or both"`
	Episodes string    `json:"episodes,omitempty" jsonschema:"how many of the videos have them"`
}

type foundness string

const (
	isFound     foundness = "found"
	isSearching foundness = "still_searching"
	isNotFound  foundness = "not_found"
	isWaiting   foundness = "waits_for_the_video"
)

const tellSubtitles = "Tell the user in which languages the subtitles are there and in which " +
	"they are not. Bazarr looks for missing ones again every 12 hours, but nobody can promise them."

// stock tells what subtitles a title really has, and whether Bazarr looks for more now, as it does
// if a search was just started. The ID is that of Radarr or Sonarr, and Bazarr must be awake.
func (s *server) stock(
	ctx context.Context, from catalog, titleID int, started bool,
) (stock bazarr.Stock, searching bool, err error) {
	if searching = started; !started {
		searching, err = s.Bazarr.Searching(ctx) // First, or what it finds meanwhile looks missing.
	}
	if err == nil {
		stock, err = s.Bazarr.Stock(ctx, from.subtitles(), titleID)
	}
	if err != nil {
		return stock, false, failed("bazarr", "tell which subtitles are there", err)
	}
	return stock, searching, nil
}

// compare lists the languages that the title should have, then others that it has anyway.
func compare(wanted bazarr.Set, stock bazarr.Stock, searching bool) []subtitles {
	all := []subtitles{}
	for _, language := range wanted {
		all = append(all, describeSubtitles(stock.In(language), stock.Videos, searching))
	}
	for _, present := range stock.Present {
		if len(bazarr.Set{present.Language}.Without(wanted)) > 0 {
			all = append(all, describeSubtitles(present, stock.Videos, false))
		}
	}
	return all
}

func describeSubtitles(present bazarr.Present, videos int, searching bool) subtitles {
	there := present.Files + present.Inside
	s := subtitles{Language: present.Name, State: isNotFound}
	switch {
	case videos == 0:
		s.State = isWaiting
	case there >= videos:
		s.State = isFound
	case searching:
		s.State = isSearching
	}
	switch {
	case present.Files > 0 && present.Inside > 0:
		s.Where = "both"
	case present.Files > 0:
		s.Where = "file"
	case present.Inside > 0:
		s.Where = "inside the video"
	}
	if videos > 1 {
		s.Episodes = fmt.Sprintf("%d of %d episodes", there, videos)
	}
	return s
}

var subtitlesInWords = map[foundness]string{
	isFound:     "found",
	isSearching: "not there yet, still searching",
	isNotFound:  "not found so far",
	isWaiting:   "not there yet, still searching", // The video is there: Bazarr learns of it soon.
}

// subtitlesLine is for the display of a download that is in the library. It is empty if nobody
// wants subtitles for the title and it has none.
func (s *server) subtitlesLine(
	ctx context.Context, from catalog, titleID int, searching func() (bool, error),
) string {
	const unknown = "\n- Subtitles: mazu cannot tell right now"
	busy, err := searching()
	if err != nil {
		return unknown
	}
	languages, _, err := s.languages(ctx, from, titleID)
	if err != nil {
		return unknown
	}
	stock, err := s.Bazarr.Stock(ctx, from.subtitles(), titleID)
	if err != nil {
		return unknown
	}
	all := compare(languages, stock, busy)
	if len(all) == 0 {
		return ""
	}
	parts := make([]string, len(all))
	for i, s := range all {
		parts[i] = s.Language + " " + subtitlesInWords[s.State]
		if s.Episodes != "" {
			parts[i] += " (" + s.Episodes + ")"
		}
	}
	return "\n- Subtitles: " + strings.Join(parts, "; ")
}

// ifFound keeps a question from promising subtitles, which nobody looks for before the download.
func ifFound(languages string) string {
	if languages == noSubtitles {
		return languages
	}
	return languages + foundOnly
}

const (
	foundOnly   = ", if found"
	noSubtitles = "None"
)
