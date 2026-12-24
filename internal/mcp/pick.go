package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

// maxFitting keeps the form short. Radarr and Sonarr list the likeliest title first.
const maxFitting = 5

// pick is a request that several titles or seasons fit. The user chooses in the same form as the
// audio and the subtitles, before anything is searched for.
type pick struct {
	asked    string // The request, in the words of the client.
	titles   []match
	seasons  []int // For a film, only 0.
	episodes string
	more     []int
	said     servarr.Choice
}

// String tells one request from another, whatever the answer in it.
func (in downloadInput) String() string {
	in.Confirm = nil
	text, _ := json.Marshal(in) // It came as JSON.
	return string(text)
}

// others are the seasons that the user wants besides this one.
func (in downloadInput) others(season int) []int {
	others := slices.DeleteFunc(slices.Clone(in.MoreSeasons), func(n int) bool { return n == season })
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
		found, err := s.find(ctx, s.catalogs[in.Kind], in.Title)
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
	case in.Season != nil:
		p.seasons = []int{*in.Season}
	case len(in.MoreSeasons) > 0:
		p.seasons = []int{slices.Min(in.MoreSeasons)}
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

// fitting returns the only title that the request can mean, or those to choose from.
func fitting(found []match, title string, year int) []match {
	ofYear := slices.DeleteFunc(slices.Clone(found), func(m match) bool { return m.Year != year })
	if len(ofYear) > 0 {
		found = ofYear
	}
	ranked, clear := rank(found, title)
	if clear {
		return ranked[:1]
	}
	return ranked[:min(len(ranked), maxFitting)]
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

func (p pick) question() string {
	question := "Download this?"
	if len(p.titles) == 1 {
		question = "Download " + titled(fmt.Sprintf("%q", p.titles[0].Title), p.titles[0].Year) + "?"
	}
	if len(p.seasons) == 1 && p.titles[0].Kind == series {
		all := append(slices.Clone(p.seasons), p.more...)
		question = strings.TrimSuffix(question, "?") + ", " + seasonList(all) + "?"
	}
	return question
}

// choices cannot know yet what the indexers have, so the qualities show no size.
func (p pick) choices(usual servarr.Preference, last servarr.Choice) choices {
	all := choices{
		Quality: []string{"1080p", "720p", "4K"},
		Audio:   []string{anyAudio}, Subtitles: subtitles(),
	}
	for _, language := range bazarr.Languages {
		all.Audio = append(all.Audio, language.Name)
	}
	putFirst(all.Quality, servarr.Preference{
		Resolution: cmp.Or(p.said.Resolution, usual.Resolution),
	}.Quality())
	putFirst(all.Audio, cmp.Or(as(all.Audio, p.said.Audio), last.Audio))
	putFirst(all.Subtitles, cmp.Or(p.said.Subtitles, last.Subtitles))
	if len(p.titles) > 1 {
		all.Titles = p.labels()
	}
	if len(p.seasons) > 1 {
		all.Seasons = p.seasons
	}
	return all
}

func (s *server) askWhich(
	request *mcp.CallToolRequest, p pick,
) (*mcp.CallToolResult, downloadOutput, error) {
	usual, err := s.Preference()
	if err != nil {
		return nil, downloadOutput{}, err
	}
	last, err := s.LastChoice()
	if err != nil {
		return nil, downloadOutput{}, err
	}
	id, all := rand.Text(), p.choices(usual, last)
	s.picks.Store(id, p)
	if canAsk(request) {
		return ask(id, p.question(), all.form()), downloadOutput{}, nil
	}
	out := downloadOutput{State: needsChoice, Proposal: id, Choices: &all, Next: askInOneGo}
	if len(p.titles) == 1 {
		out.Title, out.Year = servarr.Untrusted(p.labels()[0]), p.titles[0].Year
	}
	return nil, out, nil
}

// picked goes on with what the user chose in a form, or with what the client says they did. It
// starts the download without another question unless what they want does not exist.
func (s *server) picked(
	ctx context.Context, request *mcp.CallToolRequest, in downloadInput, p pick,
	answer *mcp.ElicitResult,
) (*mcp.CallToolResult, downloadOutput, error) {
	if p.asked != in.String() {
		return nil, downloadOutput{}, problem("the answer belongs to another request, so nothing " +
			"was started; call download again")
	}
	label, season, chose := p.labels()[0], (*int)(nil), choice{}
	if in.Confirm != nil {
		label, season, chose = string(in.Confirm.Title), in.Confirm.Season, in.Confirm.choice
	} else {
		if answer.Action != "accept" {
			s.picks.Delete(request.Params.RequestState)
			return nil, downloadOutput{State: declined, Next: noAnswer}, nil
		}
		label = cmp.Or(text(answer.Content["title"]), label)
		if number, err := strconv.Atoi(text(answer.Content["season"])); err == nil {
			season = &number
		}
		chose = choice{
			Quality:   text(answer.Content["quality"]),
			Audio:     text(answer.Content["audio"]),
			Subtitles: text(answer.Content["subtitles"]),
		}
	}
	wanted, err := p.target(label, season)
	if err != nil {
		return nil, downloadOutput{}, err
	}
	said, err := downloadInput{
		Quality: cmp.Or(chose.Quality, in.Quality), Audio: cmp.Or(chose.Audio, in.Audio),
		Subtitles: cmp.Or(chose.Subtitles, in.Subtitles),
	}.said()
	if err != nil {
		return nil, downloadOutput{}, err
	}
	return s.downloadChosen(ctx, request, in, wanted, said, true)
}
