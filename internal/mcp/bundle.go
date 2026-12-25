package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/mazu/internal/servarr"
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
	return append(kept, p.refused(audio, countEpisodes(all[0].offers))...), asKept
}

// refused has what Radarr or Sonarr would not pick, but can download and import.
func (p proposal) refused(audio string, episodes int) []bundle {
	if p.beyond {
		return nil // The others are all like that.
	}
	var refused []bundle
	for _, o := range p.listed {
		reason := o.Refusal()
		wantsOriginal := slices.ContainsFunc(o.Rejections, servarr.WantsOriginal)
		if reason == "" || o.Seeders == 0 || o.Quality.Resolution == 0 || !o.speaks(audio) ||
			audio == "" && wantsOriginal || len(o.episodes) < episodes ||
			checkFree(o, p.there) != nil {
			continue
		}
		// It can be a season whose name Sonarr misread, and would bring episodes that are there.
		if p.wanted.kind == series && reason == "too large" && len(o.episodes) == 1 {
			continue
		}
		name := servarr.ResolutionName(o.Quality.Resolution)
		b := quality{name: name, resolution: o.Quality.Resolution}.bundle(o)
		b.refused = reason
		refused = append(refused, b)
	}
	return refused
}

// rank is where Radarr or Sonarr lists the first release, with the best first.
func (p proposal) rank(b bundle) int { return slices.IndexFunc(p.offers, b.offers[0].is) }

func (o offer) is(other offer) bool {
	return o.GUID == other.GUID && o.IndexerID == other.IndexerID
}

// needless reports whether other makes b superfluous: it is the same, or tells as much or more and
// brings more episodes or, instead of several torrents, as many.
func (b bundle) needless(other bundle) bool {
	return slices.EqualFunc(b.offers, other.offers, offer.is) || other.covers(b) &&
		(len(b.offers) > 1 || countEpisodes(other.offers) > countEpisodes(b.offers))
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
	return slices.Insert(slices.Delete(slices.Clone(bundles), index, index+1), 0, bundles[index])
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

// chooseBundle shows a few and, if the user wants, all.
func (p proposal) chooseBundle(
	ctx context.Context, bundles []bundle, choose Chooser,
) (int, error) {
	const question = "torrent:"
	few := shortList(bundles)
	if len(few) == len(bundles) {
		return choose(ctx, question, p.lines(bundles))
	}
	shown := make([]bundle, len(few))
	for i, index := range few {
		shown[i] = bundles[index]
	}
	picked, err := choose(ctx, question,
		append(p.lines(shown), fmt.Sprintf("show all %d", len(bundles))))
	if err != nil || picked < len(few) {
		return few[min(picked, len(few)-1)], err
	}
	return choose(ctx, question, p.lines(bundles))
}

// shortList returns where the current one is, the best of each resolution, the best of each quality
// and then the next ones, up to maxLines and in their order.
func shortList(bundles []bundle) []int {
	chosen := []int{0}
	for _, alike := range []func(a, b bundle) bool{
		func(a, b bundle) bool { return a.resolution == b.resolution },
		bundle.alike,
		func(bundle, bundle) bool { return false },
	} {
		for i, b := range bundles {
			if len(chosen) < maxLines && b.refused == "" && !slices.Contains(chosen, i) &&
				!slices.ContainsFunc(bundles[:i], func(a bundle) bool { return alike(a, b) }) {
				chosen = append(chosen, i)
			}
		}
	}
	slices.Sort(chosen)
	return chosen
}

// facts describes a bundle without its seeders and where it comes from.
func (p proposal) facts(b bundle) []string {
	name, codec, source := shown(b.name), b.codec, b.source
	if b.lower {
		name = "up to " + name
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
	return strings.Join(append(facts, b.indexers()), ", ")
}

// lines describes the bundles in aligned columns.
func (p proposal) lines(bundles []bundle) []string {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for _, b := range bundles {
		_, seeders := total(b.offers)
		refused := ""
		if b.refused != "" {
			refused = "refused: " + b.refused
		}
		fmt.Fprintf(table, "%s\tseeders: %d\t%s\t%s\t%s\n",
			strings.Join(p.facts(b), "\t"), seeders, b.indexers(), b.group(), refused)
	}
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
