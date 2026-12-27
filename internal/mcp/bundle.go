package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

// bundle is what one line of the list downloads: a torrent or, where no single one has as many
// episodes, several. The codec and source are empty if one of them does not tell, and mixed if they
// differ.
type bundle struct {
	quality
	codec, source string
	lower         bool   // Some episodes only exist in a lower resolution.
	refused       string // Why Radarr or Sonarr would not pick it, or empty if they would.
}

const (
	mixed = "mixed"
	// maxLines is for the list before the user asks for all of it.
	maxLines = 10
	maxGroup = 20
)

func (q quality) bundle(offers ...offer) bundle {
	q.offers = offers
	b := bundle{quality: q}
	b.codec = shared(offers, offer.Codec)
	b.source = shared(offers, offer.Source)
	b.lower = slices.ContainsFunc(offers, func(o offer) bool {
		return o.Quality.Resolution != q.resolution
	})
	return b
}

func shared(offers []offer, tell func(offer) string) string {
	first := tell(offers[0])
	for _, o := range offers[1:] {
		if tell(o) != first {
			return mixed
		}
	}
	return first
}

// bundles starts with the usual one, which has the codec and source that the title keeps to, unless
// nothing does. What Radarr or Sonarr refuse comes last.
func (p proposal) bundles(audio string) (kept []bundle, asKept bool) {
	var all []bundle
	like := p
	like.offers = slices.DeleteFunc(slices.Clone(p.offers), func(o offer) bool {
		return !p.kept.Allows(o.Release)
	})
	if usual := like.qualities(audio); len(usual) > 0 {
		all, asKept = append(all, usual[0].bundle(usual[0].offers...)), true
	}
	for _, q := range p.qualities(audio) {
		all = append(all, q.bundle(q.offers...))
		start := len(all)
		for _, codec := range []string{"", servarr.X264, servarr.X265} {
			for _, source := range []string{"", servarr.NoBluray, servarr.Bluray} {
				alike := slices.DeleteFunc(slices.Clone(p.offers), func(o offer) bool {
					return o.Quality.Resolution != q.resolution || codec != "" && o.Codec() != codec ||
						source != "" && o.Source() != source
				})
				if offers := best(alike, q.resolution, audio); len(offers) > 0 {
					all = append(all, q.bundle(offers...))
				}
			}
		}
		for _, o := range p.offers {
			if o.Quality.Resolution == q.resolution && o.speaks(audio) {
				all = append(all, q.bundle(o))
			}
		}
		slices.SortStableFunc(all[start:], func(a, b bundle) int { return p.rank(a) - p.rank(b) })
	}
	for i, b := range all {
		// Of two that make each other needless, the first one stays.
		if i == 0 || !slices.ContainsFunc(kept, b.needless) &&
			!slices.ContainsFunc(all[i+1:], func(other bundle) bool {
				return b.needless(other) && !other.needless(b)
			}) {
			kept = append(kept, b)
		}
	}
	return append(kept, p.refused(audio)...), asKept
}

// refused has what Radarr or Sonarr would not pick, but can download and import. What nobody shares
// comes last, and still shows: indexers can be wrong about it.
func (p proposal) refused(audio string) []bundle {
	var refused, dead []bundle
	for _, o := range p.listed {
		if reason, _ := p.verdict(o, audio); reason != "" {
			name := servarr.ResolutionName(o.Quality.Resolution)
			b := quality{name: name, resolution: o.Quality.Resolution}.bundle(o)
			b.refused = reason
			if o.Seeders == 0 {
				dead = append(dead, b)
			} else {
				refused = append(refused, b)
			}
		}
	}
	return append(refused, dead...)
}

// omission is how many torrents of the search are not in the list, for one reason.
type omission struct {
	reason string
	count  int
}

// omissions has the most common reason first.
func (p proposal) omissions(audio string) []omission {
	var all []omission
	for _, o := range p.listed {
		_, reason := p.verdict(o, audio)
		if reason == "" {
			continue
		}
		i := slices.IndexFunc(all, func(o omission) bool { return o.reason == reason })
		if i < 0 {
			i, all = len(all), append(all, omission{reason: reason})
		}
		all[i].count++
	}
	slices.SortStableFunc(all, func(a, b omission) int { return b.count - a.count })
	return all
}

// verdict says why Radarr or Sonarr refuse a release that they can download all the same, or why
// the list has to omit it. It says nothing about one that is among the offers.
func (p proposal) verdict(o offer, audio string) (refused, omitted string) {
	const other = "refused for another reason"
	reason := o.Refusal()
	switch {
	case checkFree(o, p.there) != nil:
		return "", "with something that is there already"
	case !o.speaks(audio):
		return "", "without " + audio + " audio"
	case len(o.Rejections) == 0:
		return "", ""
	case o.Quality.Resolution == 0:
		return "", "of unknown quality, such as cinema recordings"
	case p.beyond && o.Seeders > 0 || audio != "" && o.IsDub():
		return "", ""
	case o.IsDub():
		return "no original audio", ""
	case reason == "":
		return "", other
	// It can be a season whose name Sonarr misread, and would bring episodes that are there.
	case p.wanted.kind == series && reason == "too large" && len(o.episodes) == 1:
		return "", other
	case audio == "" && slices.ContainsFunc(o.Rejections, servarr.WantsOriginal):
		if reason == servarr.NoSeeders {
			return "no original audio", ""
		}
		return "no original audio, " + reason, ""
	default:
		return reason, ""
	}
}

// rank is where Radarr or Sonarr lists the first release, with the best first.
func (p proposal) rank(b bundle) int { return slices.IndexFunc(p.offers, b.offers[0].is) }

func (o offer) is(other offer) bool {
	return o.GUID == other.GUID && o.IndexerID == other.IndexerID
}

// needless reports whether other makes b superfluous: it is the same or, if b is several torrents,
// covers it. A torrent of its own always has a line.
func (b bundle) needless(other bundle) bool {
	same := slices.EqualFunc(b.offers, other.offers, offer.is)
	return same || len(b.offers) > 1 && other.covers(b)
}

// outdone reports whether other covers b and brings more episodes.
func (b bundle) outdone(other bundle) bool {
	return other.refused == "" && other.covers(b) &&
		countEpisodes(other.offers) > countEpisodes(b.offers)
}

// covers reports whether b tells as much as other or more, and brings as many episodes.
func (b bundle) covers(other bundle) bool {
	covers := func(value, other string) bool {
		return value == other || other == "" || other == mixed && value != ""
	}
	return b.resolution == other.resolution && (!b.lower || other.lower) &&
		covers(b.codec, other.codec) && covers(b.source, other.source) &&
		countEpisodes(b.offers) >= countEpisodes(other.offers)
}

// alike reports whether both have the same quality.
func (b bundle) alike(other bundle) bool {
	return b.resolution == other.resolution && b.codec == other.codec && b.source == other.source
}

// startWith moves one to the front, where Enter keeps it. The others stay in their order.
func startWith(bundles []bundle, index int) []bundle {
	return slices.Concat(bundles[index:index+1], bundles[:index], bundles[index+1:])
}

// closest finds wanted, or what is most like it, or else the first.
func closest(bundles []bundle, wanted bundle) int {
	for _, fits := range []func(bundle) bool{
		func(b bundle) bool { return slices.EqualFunc(b.offers, wanted.offers, offer.is) },
		func(b bundle) bool { return b.refused == "" && b.alike(wanted) },
		func(b bundle) bool { return b.refused == "" && b.resolution == wanted.resolution },
	} {
		if index := slices.IndexFunc(bundles, fits); index >= 0 {
			return index
		}
	}
	return 0
}

// speaks reports whether all of it has this audio. Any will do if there is no name.
func (b bundle) speaks(audio string) bool {
	return audio == "" || !slices.ContainsFunc(b.offers, func(o offer) bool {
		return !slices.Contains(o.Languages, servarr.Language{Name: audio})
	})
}

// audioOf is the audio that the user takes with a bundle: still the one before, if it has that, or
// the language of a dub.
func (p proposal) audioOf(b bundle, before string) string {
	if audioName(before) != "" && b.speaks(before) {
		return before
	}
	for _, o := range b.offers {
		if slices.Contains(o.Languages, p.title.original) {
			return anyAudio
		}
	}
	for _, language := range b.offers[0].Languages {
		if b.speaks(language.Name) {
			return language.Name
		}
	}
	return anyAudio
}

// audioShown names the languages of a bundle, or nothing if it only has the original one.
func (p proposal) audioShown(b bundle) string {
	languages := spoken(b.offers)
	if len(languages) == 1 && languages[0] == p.title.original.Name {
		return ""
	}
	return strings.Join(languages, ", ")
}

// counts tells how many torrents there are of each resolution, so that nobody has to look for one
// that does not exist.
func (p proposal) counts(bundles []bundle, audio string) string {
	pickable, refused, omitted := map[int]int{}, map[int]bool{}, map[int]int{}
	for _, b := range bundles {
		if b.refused != "" && b.refused != servarr.NoSeeders {
			refused[b.resolution] = true
		} else if len(b.offers) == 1 {
			pickable[b.resolution]++
		}
	}
	for _, o := range p.listed {
		if _, reason := p.verdict(o, audio); reason != "" {
			omitted[o.Quality.Resolution]++
		}
	}
	var counts []string
	for _, resolution := range slices.Backward(servarr.Resolutions) {
		count := "none"
		switch {
		case pickable[resolution] > 0:
			count = fmt.Sprint(pickable[resolution])
		case refused[resolution]:
			count = "only refused"
		case omitted[resolution] > 0:
			count = fmt.Sprintf("%d left out", omitted[resolution])
		}
		counts = append(counts, servarr.ResolutionName(resolution)+": "+count)
	}
	return strings.Join(counts, "   ")
}

// chooseBundle shows a few and, if the user wants, all. Typing filters all of them at once.
func (p proposal) chooseBundle(
	ctx context.Context, out io.Writer, bundles []bundle, audio string, choose Chooser,
) (int, error) {
	question := p.counts(bundles, audio) + "\ntorrent:"
	// pick shows the options, which text gives again once more is known about the seeders.
	pick := func(options []bundle, text func() []string) (int, error) {
		more := More{All: p.lines(bundles)}
		if p.recount != nil {
			more.Refresh = func(ctx context.Context, visible <-chan []int, show func([]string)) {
				before := len(text())
				p.recount(ctx, visible, func(line int) []offer {
					switch {
					case line >= before:
						return bundles[line-before].offers
					case line < len(options):
						return options[line].offers
					}
					return nil // "show all"
				}, func() { show(append(text(), p.lines(bundles)...)) })
			}
		}
		return choose(ctx, question, text(), more)
	}
	chooseFromAll := func() (int, error) {
		label := "left out"
		for _, o := range p.omissions(audio) {
			fmt.Fprint(out, style.Fact(label, fmt.Sprintf("%d %s", o.count, o.reason)))
			label = ""
		}
		picked, err := pick(bundles, func() []string { return p.lines(bundles) })
		return picked % len(bundles), err
	}
	few := shortList(bundles)
	if len(few) == len(bundles) {
		return chooseFromAll()
	}
	shown := make([]bundle, len(few))
	for i, index := range few {
		shown[i] = bundles[index]
	}
	for {
		picked, err := pick(shown, func() []string {
			return append(p.lines(shown), fmt.Sprintf("show all %d", len(bundles)))
		})
		switch {
		case err != nil:
			return 0, err
		case picked < len(few):
			return few[picked], nil
		case picked > len(few):
			return picked - len(few) - 1, nil
		}
		if picked, err = chooseFromAll(); !errors.Is(err, ErrBack) {
			return picked, err
		}
	}
}

// shortList returns where the current one is, the best of each resolution, the best of each indexer
// even if refused, the best of each quality and then the next ones, in the order of bundles. Only
// the indexers can make it longer than maxLines.
func shortList(bundles []bundle) []int {
	chosen := []int{0}
	var candidates, indexers []int
	for i, b := range bundles {
		if b.refused == "" && !slices.ContainsFunc(bundles, b.outdone) {
			candidates = append(candidates, i)
		}
	}
	addFirst := func(alike func(a, b bundle) bool) {
		for n, i := range candidates {
			if len(chosen) < maxLines && !slices.Contains(chosen, i) &&
				!slices.ContainsFunc(candidates[:n], func(before int) bool {
					return alike(bundles[before], bundles[i])
				}) {
				chosen = append(chosen, i)
			}
		}
	}
	addFirst(func(a, b bundle) bool { return a.resolution == b.resolution })
	for i, b := range bundles {
		id := b.offers[0].IndexerID
		if len(b.offers) > 1 || slices.Contains(indexers, id) {
			continue
		}
		indexers = append(indexers, id)
		if !slices.Contains(chosen, i) {
			chosen = append(chosen, i)
		}
	}
	addFirst(bundle.alike)
	addFirst(func(bundle, bundle) bool { return false })
	slices.Sort(chosen)
	return chosen
}

// facts describes a bundle without its seeders and where it comes from.
func (p proposal) facts(b bundle) []string {
	name, codec, source := shown(b.name), b.codec, b.source
	if b.lower {
		name += " or lower" // Typing the resolution finds it first.
	}
	if codec == "" {
		codec = "codec ?"
	}
	switch source {
	case "":
		source = "source ?"
	case servarr.NoBluray:
		source = "no Blu-ray"
	}
	size, _ := total(b.offers)
	facts := []string{name, codec, source, formatSize(size)}
	if p.wanted.kind == series {
		facts = append(facts, fmt.Sprintf("episodes: %d", countEpisodes(b.offers)))
	}
	return facts
}

// indexers names where the torrents come from.
func (b bundle) indexers() string {
	var names []string
	if len(b.offers) > 1 {
		names = append(names, fmt.Sprintf("%d torrents", len(b.offers)))
	}
	for _, o := range b.offers {
		name := strings.TrimSuffix(string(o.Indexer), " (Prowlarr)") // Prowlarr adds it for Sonarr.
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// group names who made all of the torrents, or nobody.
func (b bundle) group() string {
	group := []rune(shared(b.offers, func(o offer) string { return string(o.Group) }))
	if len(b.offers) > 1 && string(group) == mixed {
		return ""
	}
	if len(group) > maxGroup {
		return string(group[:maxGroup]) + "…"
	}
	return string(group)
}

// summary only tells the seeders if there are few, so that it fits on a line.
func (p proposal) summary(b bundle) string {
	facts := p.facts(b)
	if _, seeders := total(b.offers); seeders < fewSeeders {
		facts = append(facts, fmt.Sprintf("seeders: %d", seeders))
	}
	if audio := p.audioShown(b); audio != "" {
		facts = append(facts, audio)
	}
	return strings.Join(append(facts, b.indexers()), ", ")
}

// lines describes the bundles in aligned columns.
func (p proposal) lines(bundles []bundle) []string {
	var rows strings.Builder
	spoken := slices.ContainsFunc(bundles, func(b bundle) bool { return p.audioShown(b) != "" })
	for _, b := range bundles {
		_, seeders := total(b.offers)
		refused := ""
		if b.refused != "" && b.refused != servarr.NoSeeders {
			refused = "refused: " + b.refused
		}
		count := fmt.Sprintf("seeders: %d", seeders)
		if !slices.ContainsFunc(b.offers, func(o offer) bool {
			return o.recount == nil || !o.recount.known
		}) {
			count += " now"
		}
		facts := append(p.facts(b), count)
		if spoken {
			facts = append(facts, p.audioShown(b))
		}
		facts = append(facts, b.indexers(), b.group(), refused)
		rows.WriteString(strings.Join(facts, "\t") + "\n")
	}
	return aligned(rows.String())
}

// aligned turns rows with tabs between the cells into lines to choose from.
func aligned(rows string) []string {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	io.WriteString(table, rows) // A Builder takes everything.
	table.Flush()
	lines := strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return lines
}

// only is the proposal with nothing but what the user picked. A dub that they picked is no longer
// one that they have to ask for. The title only keeps to its codec and source if the pick has them.
func (p proposal) only(picked bundle) proposal {
	p.offers = slices.Clone(picked.offers)
	for i := range p.offers {
		p.offers[i].dub = false
	}
	p.first.Source, p.first.Codec = p.kept.Source, p.kept.Codec
	for _, o := range p.offers {
		if !(servarr.Choice{Source: p.kept.Source}).Allows(o.Release) {
			p.first.Source = ""
		}
		if !(servarr.Choice{Codec: p.kept.Codec}).Allows(o.Release) {
			p.first.Codec = ""
		}
	}
	return p
}
