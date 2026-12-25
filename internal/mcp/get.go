package mcp

import (
	"context"
	"fmt"
	"io"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

// Order is a request from the terminal. What the user did not say is empty.
type Order struct {
	Text                      string
	Quality, Audio, Subtitles string
	Season                    *int
	Episodes                  []int
}

// Chooser lets the user pick one of the options and returns its index. The first is the usual one.
type Chooser func(ctx context.Context, question string, options []string) (int, error)

// Get downloads what the user orders in the terminal, in the same way as the tool download.
func Get(
	ctx context.Context, services Services, order Order, out io.Writer, choose Chooser,
) error {
	// A closed terminal must fail a write, not kill the process while a title is in the library.
	signal.Ignore(syscall.SIGPIPE)
	s := newServer(services)
	defer s.close()
	agreed, answer, err := s.settleOrder(ctx, order, out, choose)
	if err != nil && ctx.Err() != nil {
		return problem("interrupted, so nothing was started")
	}
	if err != nil {
		return err
	}
	begun, err := s.start(ctx, agreed, answer)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Downloading %s:\n", agreed.name())
	for _, r := range begun.Releases {
		fmt.Fprintf(out, "  %s\n", r.line())
	}
	fmt.Fprintln(out, "It will be in Jellyfin when it is complete. Until then, `mazu ls` shows its "+
		"progress.")
	if agreed.shownSubtitles(answer.Subtitles) != noSubtitles {
		fmt.Fprintln(out, "Bazarr looks for the subtitles after that, and may find none.")
	}
	if len(begun.Problems) > 0 {
		return problem(strings.Join(begun.Problems, "\n"))
	}
	return nil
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
	fmt.Fprintf(out, "Looking for %q...\n", order.Text)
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
	index := 0
	if !clear || len(found.Problems) > 0 {
		if index, err = choose(ctx, "Which one do you mean?", labels(matches)); err != nil {
			return target{}, err
		}
	}
	m := matches[index]
	chosen := target{kind: m.Kind, id: m.ID}
	if m.Kind == series {
		chosen.episodes = joinEpisodes(order.Episodes)
		if order.Season != nil {
			chosen.season = *order.Season
		} else if chosen.season, err = m.askSeason(ctx, choose); err != nil {
			return target{}, err
		}
	}
	fmt.Fprintf(out, "Asking the indexers for %s, which can take a minute...\n", m.label())
	return chosen, nil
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

// titled leaves out a year that nobody knows yet.
func titled(name string, year int) string {
	if year == 0 {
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
	index, err := choose(ctx, "Which season?", labels)
	if err != nil {
		return 0, err
	}
	return numbers[index], nil
}

// confirm shows what would be downloaded until the user says yes or no. It starts with what they
// said or, for the rest, the usual, so that Enter is enough. The proposal that it returns offers
// only the quality that they agreed to.
func (p proposal) confirm(
	ctx context.Context, out io.Writer, choose Chooser,
) (proposal, choice, error) {
	if p.missing() {
		fmt.Fprintln(out, "Not everything that you asked for is available.")
	}
	if reasons := p.reasons(); len(reasons) > 0 {
		fmt.Fprintf(out, "Every release has a drawback: %q.\n", reasons)
	}
	audio, answer := p.audio(), p.complete(choice{})
	varieties, asKept := p.varieties(audioName(answer.Audio))
	if !asKept {
		fmt.Fprintf(out, "Nothing is %s, as you wanted this title before.\n",
			strings.Join(p.kept.Limits(), " and "))
	}
	for {
		change, err := choose(ctx, "Download "+p.name()+"?", []string{
			"Yes",
			"Change quality    " + p.summary(varieties[0]),
			"Change audio      " + answer.Audio,
			"Change subtitles  " + p.shownSubtitles(answer.Subtitles),
			"No",
		})
		if err != nil {
			return p, choice{}, err
		}
		picked := 0
		switch change {
		case 0:
			answer.Quality = varieties[0].name
			return p.only(varieties[0]), answer, nil
		case 1:
			if picked, err = choose(ctx, "Quality:", p.lines(varieties)); err == nil {
				varieties = startWith(varieties, picked)
			}
		case 2:
			picked, err = choose(ctx, "Audio, guessed from the names of the releases:", audio)
			if err == nil {
				answer.Audio = audio[picked]
				// Only what exists with the audio.
				others, _ := p.varieties(audioName(answer.Audio))
				varieties = startWith(others, closest(others, varieties[0]))
			}
		case 3:
			answer.Subtitles, err = chooseSubtitles(ctx, choose)
		default:
			err = problem("nothing was started")
		}
		if err != nil {
			return p, choice{}, err
		}
	}
}

// chooseSubtitles takes one language after the other, until the user wants no more.
func chooseSubtitles(ctx context.Context, choose Chooser) (string, error) {
	picked, err := choose(ctx, "Subtitles, looked for once the video is in the library:",
		append([]string{usualSubtitles}, languageNames(bazarr.Languages)...))
	if err != nil || picked == 0 {
		return usualSubtitles, err
	}
	chosen := bazarr.Set(bazarr.Languages[picked-1 : picked])
	for {
		others := bazarr.Set(bazarr.Languages).Without(chosen)
		picked, err := choose(ctx, "Subtitles: "+chosen.String()+". Another language too?",
			append([]string{"No"}, languageNames(others)...))
		if err != nil || picked == 0 {
			return chosen.String(), err
		}
		chosen = chosen.With(others[picked-1 : picked])
	}
}

// line describes a release without its name, which is text from strangers.
func (r release) line() string {
	parts := []string{r.Quality, r.Size, fmt.Sprintf("seeders: %d", r.Seeders)}
	if len(r.Languages) > 0 {
		parts = append(parts, "audio: "+strings.Join(r.Languages, " and "))
	}
	if len(r.Episodes) > 0 {
		parts = append(parts, "episodes: "+joinEpisodes(r.Episodes))
	}
	return strings.Join(append(parts, r.Warnings...), ", ")
}
