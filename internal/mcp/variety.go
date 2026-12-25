package mcp

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

// variety is a quality with the codec and source that all of its releases have. These are empty if
// one of them does not tell, and mixed if they differ.
type variety struct {
	quality
	codec, source string
	lower         bool // Some episodes only exist in a lower resolution.
}

const mixed = "mixed"

func (q quality) variety() variety {
	v := variety{quality: q}
	v.codec = shared(q.offers, offer.Codec)
	v.source = shared(q.offers, offer.Source)
	v.lower = slices.ContainsFunc(q.offers, func(o offer) bool {
		return o.Quality.Resolution != q.resolution
	})
	return v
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

// varieties starts with the usual quality, which has the codec and source that the title keeps to,
// unless nothing does. The others are those that exist, without the ones that another covers.
func (p proposal) varieties(audio string) (kept []variety, asKept bool) {
	var all []variety
	like := p
	like.offers = slices.DeleteFunc(slices.Clone(p.offers), func(o offer) bool {
		return !p.kept.Allows(o.Release)
	})
	if usual := like.qualities(audio); len(usual) > 0 {
		all, asKept = append(all, usual[0].variety()), true
	}
	for _, q := range p.qualities(audio) {
		all = append(all, q.variety())
		for _, codec := range []string{"", servarr.X264, servarr.X265} {
			for _, source := range []string{"", servarr.NoBluray, servarr.Bluray} {
				alike := slices.DeleteFunc(slices.Clone(p.offers), func(o offer) bool {
					return o.Quality.Resolution != q.resolution || codec != "" && o.Codec() != codec ||
						source != "" && o.Source() != source
				})
				if q.offers = best(alike, q.resolution, audio); len(q.offers) > 0 {
					all = append(all, q.variety())
				}
			}
		}
	}
	for i, v := range all {
		covered := func(by variety) bool { return by.covers(v) }
		// Of two that cover each other, the first one stays.
		if i == 0 || !slices.ContainsFunc(kept, covered) &&
			!slices.ContainsFunc(all[i+1:], func(by variety) bool { return covered(by) && !v.covers(by) }) {
			kept = append(kept, v)
		}
	}
	return kept, asKept
}

// covers reports whether v tells as much as other or more, and brings as many episodes.
func (v variety) covers(other variety) bool {
	covers := func(value, other string) bool {
		return value == other || other == "" || other == mixed && value != ""
	}
	return v.resolution == other.resolution && (!v.lower || other.lower) &&
		covers(v.codec, other.codec) && covers(v.source, other.source) &&
		countEpisodes(v.offers) >= countEpisodes(other.offers)
}

// lines describes the varieties in aligned columns.
func (p proposal) lines(varieties []variety) []string {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for _, v := range varieties {
		name, codec, source := v.name, v.codec, v.source
		if v.lower {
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
		size, seeders := total(v.offers)
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t", name, codec, source, formatSize(size))
		if p.wanted.kind == series {
			fmt.Fprintf(table, "episodes: %d\t", countEpisodes(v.offers))
		}
		fmt.Fprintf(table, "seeders: %d\n", seeders)
	}
	table.Flush()
	return strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
}

// only is the proposal with nothing but what the user picked. A dub that they picked is no longer
// one that they have to ask for. The title only keeps to its codec and source if the pick has them.
func (p proposal) only(picked variety) proposal {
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
