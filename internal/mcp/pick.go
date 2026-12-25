package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

// pick is a request that several titles or seasons fit. The user chooses together with the
// quality, before anything is searched for.
type pick struct {
	asked    string // The request, in the words of the client.
	titles   []match
	seasons  []int // For a film, only 0.
	episodes string
	more     []int
	said     servarr.Choice
	shown    servarr.Choice // What the question names.

	usualSubtitles string // What "As set in Bazarr" in shown means, if known.
}

// String tells one request from another, whatever the answer in it.
func (in downloadInput) String() string {
	in.Confirm = nil
	text, _ := json.Marshal(in) // It came as JSON.
	return string(text)
}

// others are the seasons that the user wants besides this one.
func (in downloadInput) others(season int) []int {
	if in.Kind != series {
		return nil
	}
	others := slices.DeleteFunc(slices.Clone(in.Seasons), func(n int) bool { return n == season })
	slices.Sort(others)
	return slices.Compact(others)
}

func seasonList(numbers []int) string {
	if len(numbers) == 1 {
		return part(numbers[0], nil)
	}
	return "seasons " + joinEpisodes(numbers)
}

// candidates finds the titles and seasons that the request can mean.
func (s *server) candidates(
	ctx context.Context, in downloadInput, said servarr.Choice,
) (pick, error) {
	p := pick{asked: in.String(), episodes: joinEpisodes(in.Episodes), said: said}
	switch {
	case in.ID != 0:
		found, _ := s.matches.get(target{kind: in.Kind, id: in.ID})
		found.Kind, found.ID = in.Kind, in.ID
		p.titles = []match{found}
	case strings.TrimSpace(in.Title) != "":
		found, err := s.named(ctx, in)
		if err != nil {
			return pick{}, err
		}
		if len(found) == 0 {
			return pick{}, problem("no " + string(in.Kind) + " has this title; try the original or " +
				"the English one")
		}
		p.titles = fitting(found, in.Title, in.Year)
	default:
		return pick{}, problem("give the title, or an id from search")
	}
	switch {
	case in.Kind == film:
		p.seasons, p.episodes = []int{0}, ""
	case len(in.Seasons) > 0:
		p.seasons = []int{slices.Min(in.Seasons)}
	default:
		p.seasons = openSeasons(p.titles)
	}
	if len(p.seasons) == 0 {
		return pick{}, problem("this series needs a season; ask the user which one they want")
	}
	if len(p.seasons) == 1 && in.Kind == series {
		p.more = in.others(p.seasons[0])
	}
	return p, nil
}

// named finds the titles that the request can mean. For more seasons of a series in the library it
// does not ask the site that Sonarr knows all others from, which can take half a minute.
func (s *server) named(ctx context.Context, in downloadInput) ([]match, error) {
	if in.Kind == film || in.Year == 0 || len(in.Seasons) == 0 {
		return s.find(ctx, s.catalogs[in.Kind], in.Title)
	}
	done, err := s.wake(ctx, "sonarr")
	if err != nil {
		return nil, err
	}
	defer done()
	owned, err := shows{s.Sonarr}.owned(ctx, in.Title, in.Year)
	if err != nil {
		return nil, failed("sonarr", "list the library", err)
	}
	// It may not know the newest season yet.
	if len(owned) == 1 && !slices.ContainsFunc(in.Seasons, func(number int) bool {
		return !slices.Contains(owned[0].Seasons, number)
	}) {
		s.matches.Store(target{kind: series, id: owned[0].ID}, owned[0])
		return owned, nil
	}
	return s.find(ctx, s.catalogs[series], in.Title)
}

// fitting returns the only title that the request can mean, or those to choose from. Radarr and
// Sonarr list the likeliest first.
func fitting(found []match, title string, year int) []match {
	ofYear := slices.DeleteFunc(slices.Clone(found), func(m match) bool { return m.Year != year })
	if year != 0 && len(ofYear) > 0 {
		found = ofYear
	}
	ranked, clear := rank(found, title)
	if clear {
		return ranked[:1]
	}
	return ranked[:min(len(ranked), maxOptions)]
}

// openSeasons starts with those that the user has nothing of. It leaves out the specials.
func openSeasons(titles []match) []int {
	var open, present []int
	for _, title := range titles {
		for _, number := range title.Seasons {
			if number == 0 || slices.Contains(open, number) || slices.Contains(present, number) {
				continue
			}
			if slices.ContainsFunc(title.Present, func(s season) bool { return s.Number == number }) {
				present = append(present, number)
			} else {
				open = append(open, number)
			}
		}
	}
	slices.Sort(open)
	slices.Sort(present)
	return append(open, present...)
}

func (p pick) labels() []string {
	var labels []string
	for _, title := range p.titles {
		label := titled(string(title.Title), title.Year)
		if slices.Contains(labels, label) {
			label += fmt.Sprintf(" [%d]", title.ID)
		}
		labels = append(labels, label)
	}
	return labels
}

// target is what the user picked. Season is nil if there was none to choose.
func (p pick) target(label string, season *int) (target, error) {
	at := slices.Index(p.labels(), label)
	number := p.seasons[0]
	if season != nil {
		number = *season
	}
	if at < 0 || !slices.Contains(p.seasons, number) || season == nil && len(p.seasons) > 1 {
		return target{}, problem("the answer is none of the choices, so nothing was started; " +
			"copy the text of a choice exactly")
	}
	title := p.titles[at]
	return target{kind: title.Kind, id: title.ID, season: number, episodes: p.episodes}, nil
}

// questions lets a choice of title or season be the yes. They cannot tell yet what the indexers
// have, so the quality shows no size.
func (p pick) questions() []question {
	var all []question
	name := ""
	if len(p.titles) == 1 {
		name = heading(p.titles[0].Title, p.titles[0].Year)
	}
	rows := []row{{"season", ""}, {"episodes", p.episodes}}
	if len(p.seasons) == 1 && p.titles[0].Kind == series {
		rows[0].value = joinEpisodes(append(slices.Clone(p.seasons), p.more...))
	}
	rows = append(rows,
		row{"quality", p.shown.Quality()},
		row{"audio", p.shown.Audio},
		row{"subtitles", ifFound(cmp.Or(p.usualSubtitles, p.shown.Subtitles))})
	if len(p.titles) > 1 {
		which := question{
			Question: card(name, rows, "Download which one? To change something, type it."),
			Header:   "Title",
		}
		for i, label := range p.labels() {
			details := string(p.titles[i].Kind)
			if p.titles[i].Kind == series {
				details = fmt.Sprintf("seasons: %d", len(p.titles[i].Seasons))
			}
			which.Options = append(which.Options, option{label, details})
		}
		all, rows = append(all, which), nil
	}
	if len(p.seasons) > 1 {
		ask := "Download which season?"
		if len(p.seasons) > maxOptions {
			ask = "Download which season, of " + joinEpisodes(p.seasons) + "?"
		}
		which := question{Question: card(name, rows, ask), Header: "Season"}
		for _, number := range p.seasons[:min(len(p.seasons), maxOptions)] {
			which.Options = append(which.Options, option{part(number, nil), p.present(number)})
		}
		all = append(all, which)
	}
	return all
}

// present tells what the library has of a season.
func (p pick) present(number int) string {
	for _, title := range p.titles {
		for _, s := range title.Present {
			if s.Number == number {
				return fmt.Sprintf("%d of %d episodes in the library", s.Videos, s.Episodes)
			}
		}
	}
	return "not in the library"
}

func (s *server) askWhich(ctx context.Context, p pick) (downloadOutput, error) {
	last, err := s.LastChoice()
	if err != nil {
		return downloadOutput{}, err
	}
	var own servarr.Choice
	if len(p.titles) == 1 {
		own = p.titles[0].kept
		languages, err := s.keptLanguages(ctx, p.titles[0])
		if err != nil {
			return downloadOutput{}, err
		}
		own.Subtitles = languages.String()
	}
	p.shown = servarr.Choice{
		Resolution: cmp.Or(p.said.Resolution, own.Resolution, servarr.DefaultResolution),
		Audio:      cmp.Or(p.said.Audio, last.Audio, anyAudio),
		Subtitles: cmp.Or(p.said.Subtitles, own.Subtitles, namedSubtitles(last.Subtitles),
			usualSubtitles),
		Source: cmp.Or(p.said.Source, own.Source),
		Codec:  cmp.Or(p.said.Codec, own.Codec),
	}
	if p.shown.Subtitles == usualSubtitles {
		p.usualSubtitles = s.usualLanguages(ctx, p.titles[0].Kind, 0)
	}
	id := rand.Text()
	s.picks.Store(id, p)
	out := downloadOutput{
		State: needsChoice, Proposal: id, Questions: p.questions(), Next: askOnce,
	}
	if len(p.titles) == 1 {
		out.Title, out.Year = servarr.Untrusted(p.labels()[0]), p.titles[0].Year
	}
	return out, nil
}

// picked goes on with what the client says that the user chose. It starts the download without
// another question unless what they want does not exist.
func (s *server) picked(ctx context.Context, in downloadInput, p pick) (downloadOutput, error) {
	if p.asked != in.String() {
		return downloadOutput{}, problem("the answer belongs to another request, so nothing " +
			"was started; call download again")
	}
	if !in.Confirm.Agreed {
		s.picks.Delete(in.Confirm.Proposal)
		return downloadOutput{State: declined, Next: noDownload}, nil
	}
	wanted, err := p.target(string(in.Confirm.Title), in.Confirm.Season)
	if err != nil {
		return downloadOutput{}, err
	}
	// What the question named counts as said: the user agreed to it.
	said, err := downloadInput{
		Quality:   cmp.Or(in.Confirm.Quality, servarr.ResolutionName(p.shown.Resolution)),
		Audio:     cmp.Or(in.Confirm.Audio, p.shown.Audio),
		Subtitles: in.Confirm.Subtitles,
		Source:    cmp.Or(in.Confirm.Source, p.shown.Source),
		Codec:     cmp.Or(in.Confirm.Codec, p.shown.Codec),
	}.said()
	if err != nil {
		return downloadOutput{}, err
	}
	// Not through said(), as the title can have a language that only the user added to Bazarr.
	said.Subtitles = cmp.Or(said.Subtitles, p.shown.Subtitles)
	out, err := s.downloadChosen(ctx, in, wanted, said, true)
	if err == nil {
		s.picks.Delete(in.Confirm.Proposal) // One yes is for one title. After an error it can try again.
	}
	return out, err
}
