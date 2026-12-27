package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

// Order is a request from the terminal. What the user did not say is empty.
type Order struct {
	Text                      string
	Quality, Audio, Subtitles string
	Season                    *int
	Episodes                  []int
}

// Chooser lets the user pick one of the options and returns its index. The first is the usual one.
// At most one More is given.
type Chooser func(
	ctx context.Context, question string, options []string, more ...More,
) (int, error)

// More is for a long list.
type More struct {
	// All is what typing searches instead of the options. Its indexes follow theirs.
	All []string
	// Refresh can be nil. It runs while the list is open, until ctx ends, and gives show the new
	// text of every line, the options and then all. Visible gets the lines on the screen whenever
	// they change, with the marked one first.
	Refresh func(ctx context.Context, visible <-chan []int, show func(lines []string))
}

// ErrBack is what a Chooser returns if the user wants the question before this one. If there is
// none, they leave.
const ErrBack = problem("nothing was started")

// Get downloads what the user orders in the terminal, in the same way as the tool download.
func Get(
	ctx context.Context, services Services, order Order, out io.Writer, choose Chooser,
) error {
	// A closed terminal must fail a write, not kill the process while a title is in the library.
	signal.Ignore(syscall.SIGPIPE)
	s := newServer(services)
	agreed, answer, err := s.settleOrLeave(ctx, order, out, choose)
	if err != nil {
		return err
	}
	defer s.close()
	begun, running, err := s.begin(ctx, agreed, answer)
	if err != nil {
		return forPeople(err)
	}
	fmt.Fprint(out, agreed.receipt(running, answer))
	if len(begun.Problems) > 0 {
		return forPeople(problem(strings.Join(begun.Problems, "\n")))
	}
	return nil
}

// forPeople puts what is worded for assistants in other words.
func forPeople(err error) error {
	if !strings.Contains(err.Error(), string(errNotOffered)) {
		return err
	}
	return problem(strings.ReplaceAll(err.Error(), string(errNotOffered),
		"no indexer offers this torrent anymore, so it was not started; run the command again"))
}

// receipt tells what was started, without the names of the releases, which are text from strangers.
func (p proposal) receipt(running []offer, answer choice) string {
	size, seeders := total(running)
	quality := answer.Quality + ", " + formatSize(size)
	if len(running) > 1 {
		quality += fmt.Sprintf(", torrents: %d", len(running))
	}
	text := "downloading " + p.name() + "\n\n" + style.Fact("quality", shown(quality))
	if p.wanted.kind == series {
		text += style.Fact("episodes", fmt.Sprint(countEpisodes(running)))
	}
	if languages := spoken(running); len(languages) > 0 {
		text += style.Fact("audio", strings.Join(languages, ", "))
	}
	if seeders < fewSeeders {
		text += style.Fact("seeders", fmt.Sprintf("%d, so it may never finish", seeders))
	}
	if wanted := p.shownSubtitles(answer.Subtitles); wanted != noSubtitles {
		text += style.Fact("subtitles", shown(wanted)+", if found after the download")
	}
	return text + style.Fact("next", "mazu ls --follow")
}

// shown writes the words of mazu itself as the terminal has them.
func shown(text string) string {
	for _, own := range []string{anyAudio, usualSubtitles, noSubtitles, unknownQuality} {
		if rest, ok := strings.CutPrefix(text, own); ok && (rest == "" || rest[0] == ',') {
			return strings.ToLower(own) + rest
		}
	}
	return text
}

// tidyTime is how long a user who left waits at most. Tidying up usually takes a tenth of a second,
// but minutes if a service hangs.
const tidyTime = time.Second

const errLeft = problem("interrupted, so nothing was started")

// settleOrLeave is settleOrder for a user who can leave at any time, with Ctrl-C or, at a question,
// Ctrl-D. If tidyTime is not enough, the title stays in the library, where nothing looks for it.
func (s *server) settleOrLeave(
	ctx context.Context, order Order, out io.Writer, choose Chooser,
) (proposal, choice, error) {
	leaving, leave := context.WithCancel(ctx)
	defer leave()
	type outcome struct {
		agreed proposal
		answer choice
		err    error
	}
	settled := make(chan outcome, 1)
	go func() {
		agreed, answer, err := s.settleOrder(leaving, order, out, func(
			ctx context.Context, question string, options []string, more ...More,
		) (int, error) {
			index, err := choose(ctx, question, options, more...)
			if err != nil && !errors.Is(err, ErrBack) {
				leave()
			}
			return index, err
		})
		if err != nil {
			s.close()
		}
		settled <- outcome{agreed, answer, err}
	}()
	var end outcome
	select {
	case end = <-settled:
	case <-leaving.Done():
		select {
		case end = <-settled:
		case <-time.After(tidyTime):
			end.err = errLeft
		}
	}
	if end.err != nil && ctx.Err() != nil {
		end.err = errLeft
	}
	return end.agreed, end.answer, end.err
}

// settleOrder finds what the user ordered and lets them confirm it. It starts nothing.
func (s *server) settleOrder(
	ctx context.Context, order Order, out io.Writer, choose Chooser,
) (proposal, choice, error) {
	said, err := downloadInput{
		Quality: order.Quality, Audio: order.Audio, Subtitles: order.Subtitles,
		Source: servarr.Any, Codec: servarr.Any, // The list shows them all.
	}.said()
	if err != nil {
		return proposal{}, choice{}, err
	}
	fmt.Fprintf(out, "looking for %q\n", order.Text)
	wanted, err := s.identify(ctx, order, out, choose)
	if err != nil {
		return proposal{}, choice{}, err
	}
	s.warmSubtitles(ctx)
	proposed, err := s.propose(ctx, downloadInput{}, wanted, said)
	if err != nil {
		return proposal{}, choice{}, err
	}
	proposed.usualSubtitles = s.usualLanguages(ctx, wanted.kind, proposed.title.id)
	proposed.recount = s.recountShown
	agreed, answer, err := proposed.confirm(ctx, out, choose)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
		defer cancel()
		s.withdraw(ctx, proposed)
	}
	return agreed, answer, err
}

// identify finds the title that the user means, and its season.
func (s *server) identify(
	ctx context.Context, order Order, out io.Writer, choose Chooser,
) (target, error) {
	wanted := searchInput{Text: order.Text}
	if order.Season != nil || len(order.Episodes) > 0 {
		wanted.Kind = series
	}
	found, err := s.search(ctx, wanted)
	if err == nil {
		err = ctx.Err() // Only one of the two services may have failed for it.
	}
	if err != nil {
		return target{}, err
	}
	for _, text := range found.Problems {
		fmt.Fprintln(out, text)
	}
	if len(found.Matches) == 0 {
		return target{}, problem("nothing was found; check the spelling or try the original title")
	}
	matches, clear := rank(found.Matches, order.Text)
	asks := !clear || len(found.Problems) > 0
	for {
		index := 0
		if asks {
			if index, err = choose(ctx, "which one do you mean?", labels(matches)); err != nil {
				return target{}, err
			}
		}
		m := matches[index]
		chosen, err := order.of(ctx, m, choose)
		if err == nil {
			fmt.Fprintf(out, "asking the indexers for %s, which can take a minute\n", m.label())
			return chosen, nil
		}
		if !errors.Is(err, ErrBack) || !asks {
			return target{}, err
		}
	}
}

// of is what the user wants of a title, once they said the season.
func (order Order) of(ctx context.Context, m match, choose Chooser) (target, error) {
	chosen := target{kind: m.Kind, id: m.ID}
	if m.Kind != series {
		return chosen, nil
	}
	chosen.episodes = joinEpisodes(order.Episodes)
	if order.Season != nil {
		chosen.season = *order.Season
		return chosen, nil
	}
	var err error
	chosen.season, err = m.askSeason(ctx, choose)
	return chosen, err
}

func (m match) label() string {
	return titled(string(m.Title), m.Year) + ", " + string(m.Kind)
}

// labels tells apart titles with the same label by their ID.
func labels(matches []match) []string {
	labels := make([]string, len(matches))
	for i, m := range matches {
		labels[i] = m.label()
		if slices.Contains(labels[:i], labels[i]) {
			labels[i] += fmt.Sprintf(" [%d]", m.ID)
		}
	}
	return labels
}

// titled leaves out a year that nobody knows yet, or that the name ends with already.
func titled(name string, year int) string {
	if year == 0 || strings.HasSuffix(name, fmt.Sprintf("(%d)", year)) {
		return name
	}
	return fmt.Sprintf("%s (%d)", name, year)
}

// rank puts the titles that are exactly text first. The first one is clear if no other one is
// and the service finds it the likeliest of its kind too: "Avengers" is also an obscure film.
func rank(matches []match, text string) (ranked []match, clear bool) {
	var exact, others []match
	for i, m := range matches {
		if !m.is(text) {
			others = append(others, m)
			continue
		}
		exact = append(exact, m)
		clear = len(exact) == 1 && (i == 0 || matches[i-1].Kind != m.Kind)
	}
	return append(exact, others...), clear
}

// is reports whether text is the title, with or without the year.
func (m match) is(text string) bool {
	return slices.ContainsFunc([]string{
		string(m.Title), fmt.Sprintf("%s %d", m.Title, m.Year), fmt.Sprintf("%s (%d)", m.Title, m.Year),
	}, func(name string) bool { return strings.EqualFold(name, text) })
}

// askSeason asks nothing if there is only one. The specials come last, so that the first season is
// the usual answer.
func (m match) askSeason(ctx context.Context, choose Chooser) (int, error) {
	if len(m.Seasons) == 0 {
		return 0, problem("Sonarr knows no season of this series yet")
	}
	numbers := slices.DeleteFunc(slices.Clone(m.Seasons), func(n int) bool { return n == 0 })
	if len(numbers) == 1 {
		return numbers[0], nil
	}
	if len(numbers) < len(m.Seasons) {
		numbers = append(numbers, 0)
	}
	labels := make([]string, len(numbers))
	for i, number := range numbers {
		labels[i] = part(number, nil)
		if number == 0 {
			labels[i] = "specials"
		}
	}
	index, err := choose(ctx, "which season?", labels)
	if err != nil {
		return 0, err
	}
	return numbers[index], nil
}

// confirm shows what would be downloaded until the user says yes or no. It starts with what they
// said or, for the rest, the usual, so that Enter is enough. The proposal that it returns offers
// only the torrents that they agreed to.
func (p proposal) confirm(
	ctx context.Context, out io.Writer, choose Chooser,
) (proposal, choice, error) {
	if p.missing() {
		fmt.Fprintln(out, "not everything that you asked for is available")
	}
	if reasons := p.reasons(); len(reasons) > 0 {
		fmt.Fprintf(out, "every release has a drawback: %q\n", reasons)
	}
	answer := p.complete(choice{})
	audio := "" // The list has every language, unless the user said one.
	if p.said.Audio != "" {
		audio = audioName(answer.Audio)
	}
	usual, asKept := p.bundles(audioName(answer.Audio))
	if !asKept {
		fmt.Fprintf(out, "nothing is %s, as you wanted this title before\n",
			strings.Join(p.kept.Limits(), " and "))
	}
	bundles, _ := p.bundles(audio)
	bundles = startWith(bundles, closest(bundles, usual[0]))
	if !bundles[0].speaks(audioName(answer.Audio)) {
		answer.Audio = anyAudio
	}
	for {
		change, err := choose(ctx, "download "+p.name()+"?", []string{
			"yes",
			"change torrent    " + p.summary(bundles[0]),
			"change subtitles  " + shown(p.shownSubtitles(answer.Subtitles)),
			"no",
		})
		if err != nil {
			return p, choice{}, err
		}
		switch change {
		case 0:
			answer.Quality = bundles[0].name
			return p.only(bundles[0]), answer, nil
		case 1:
			var picked int
			if picked, err = p.chooseBundle(ctx, out, bundles, audio, choose); err == nil {
				bundles = startWith(bundles, picked)
				answer.Audio = p.audioOf(bundles[0], answer.Audio)
			}
		case 2:
			var subtitles string
			if subtitles, err = chooseSubtitles(ctx, choose); err == nil {
				answer.Subtitles = subtitles
			}
		default:
			return p, choice{}, problem("nothing was started")
		}
		if err != nil && !errors.Is(err, ErrBack) {
			return p, choice{}, err
		}
	}
}

// chooseSubtitles takes one language after the other, until the user wants no more.
func chooseSubtitles(ctx context.Context, choose Chooser) (string, error) {
	var chosen bazarr.Set
	for {
		question := "subtitles, looked for once the video is in the library:"
		enough, answer := shown(usualSubtitles), usualSubtitles
		if len(chosen) > 0 {
			enough, answer = "no", chosen.String()
			question = "subtitles: " + answer + "; another language too?"
		}
		others := bazarr.Set(bazarr.Languages).Without(chosen)
		options := []string{enough}
		for _, language := range others {
			options = append(options, language.Name)
		}
		picked, err := choose(ctx, question, options)
		switch {
		case errors.Is(err, ErrBack) && len(chosen) > 0:
			chosen = nil
		case err != nil || picked == 0:
			return answer, err
		default:
			chosen = chosen.With(others[picked-1 : picked])
		}
	}
}
