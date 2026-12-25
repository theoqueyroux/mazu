package mcp

import (
	"context"
	"fmt"
	"io"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/theoqueyroux/mazu/internal/style"
)

// SubtitleOrder is a request from the terminal about the subtitles of a title in the library. With
// neither Add nor Remove, it only asks which are there.
type SubtitleOrder struct{ Text, Add, Remove string }

// Subtitles shows which subtitles a title has and changes its languages, in the same way as the
// tool subtitles.
func Subtitles(
	ctx context.Context, services Services, order SubtitleOrder, out io.Writer, choose Chooser,
) error {
	in := subtitlesInput{Add: order.Add, Remove: order.Remove}
	if _, _, err := in.languages(); err != nil {
		return err
	}
	// A closed terminal must fail a write, not kill the process between two changes of a title.
	signal.Ignore(syscall.SIGPIPE)
	s := newServer(services)
	defer s.close()
	fmt.Fprintln(out, "asking bazarr, which can take a minute if it sleeps")
	done, err := s.wakeEach(ctx, "radarr", "sonarr", "bazarr")
	if err != nil {
		return err
	}
	defer done()
	wanted, err := s.pickKnown(ctx, order.Text, choose)
	if err != nil {
		return err
	}
	in.Kind, in.ID = wanted.Kind, wanted.ID
	told, err := s.changeSubtitles(ctx, in)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, told.text(wanted))
	return err
}

// pickKnown finds the title of the library that the user means.
func (s *server) pickKnown(ctx context.Context, text string, choose Chooser) (match, error) {
	found, err := s.findKnown(ctx, text)
	if err != nil || len(found) == 1 {
		return append(found, match{})[0], err
	}
	index, err := choose(ctx, "which one do you mean?", labels(found))
	if err != nil {
		return match{}, err
	}
	return found[index], nil
}

// findKnown returns the titles of the library that are called text or, if none is, that have it in
// their name. There is at least one.
func (s *server) findKnown(ctx context.Context, text string) ([]match, error) {
	var exact, similar []match
	for _, kind := range []kind{film, series} {
		from := s.catalogs[kind]
		titles, err := from.all(ctx)
		if err != nil {
			return nil, failed(from.service(), "list the library", err)
		}
		for _, m := range titles {
			if m.is(text) {
				exact = append(exact, m)
			} else if strings.Contains(strings.ToLower(m.label()), strings.ToLower(text)) {
				similar = append(similar, m)
			}
		}
	}
	if len(exact) > 0 {
		similar = exact
	}
	if len(similar) == 0 {
		return nil, problem(fmt.Sprintf("nothing in the library is called %q; `mazu ls` shows "+
			"what is there", text))
	}
	slices.SortFunc(similar, func(a, b match) int { return strings.Compare(a.label(), b.label()) })
	return similar, nil
}

// text writes the answer for people.
func (o subtitlesOutput) text(of match) string {
	next := map[subtitleChange]string{
		changeWaits:    "bazarr looks for them once the video is in the library",
		changeSearches: "bazarr looks for the missing ones now, which takes some minutes",
		changeSaved:    "the languages are saved, but bazarr looks for them only at the next download",
	}[o.change]
	name := titled(string(o.Title), o.Year)
	lines := []string{"", name, ""}
	switch {
	case o.untold:
		lines = append(lines, style.Label("wanted")+shown(o.Languages),
			style.Label("found")+"bazarr does not tell right now")
	case len(o.Subtitles) == 0:
		lines = append(lines, "no subtitles, and none are wanted")
		next = fmt.Sprintf("mazu subtitles %q --add English", name)
	default:
		text := table("subtitles\tstate\twhere", o.Subtitles, func(s subtitles) []string {
			state := subtitlesInWords[s.State]
			switch {
			case s.State == isWaiting:
				state = "waits for the video"
			case s.State != isFound && s.Where != "":
				state = "only " + s.Episodes
				if s.State == isSearching {
					state += ", still searching"
				}
			}
			where := s.Where
			if where == "both" {
				where = "file or inside the video"
			}
			return []string{s.Language, state, where}
		})
		for line := range strings.Lines(text) {
			lines = append(lines, strings.TrimRight(line, " \n"))
		}
	}
	if next != "" {
		lines = append(lines, "", style.Label("next")+next)
	}
	return strings.Join(lines, "\n") + "\n"
}
