package mcp

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	anyAudio       = "Any"
	usualSubtitles = "As set in Bazarr"
)

// choices are the answers that the user can pick. The first of each is the usual one.
type choices struct {
	Titles    []string `json:"untrusted_titles,omitempty"`
	Seasons   []int    `json:"seasons,omitempty"`
	Quality   []string `json:"quality" jsonschema:"any sizes are for the first audio"`
	Audio     []string `json:"audio" jsonschema:"a guess from the names of the releases"`
	Subtitles []string `json:"subtitles" jsonschema:"looked for after the import; may not exist"`
}

// choice has one entry of each of the choices, or nothing for the usual one.
type choice struct {
	Quality   string `json:"quality,omitempty"`
	Audio     string `json:"audio,omitempty"`
	Subtitles string `json:"subtitles,omitempty"`
}

// audioName is empty if every language will do.
func audioName(answer string) string {
	if answer == anyAudio {
		return ""
	}
	return answer
}

func (p proposal) choices() choices {
	all := choices{Audio: []string{anyAudio}, Subtitles: subtitles()}
	shown, audio := p.shown()
	for _, quality := range shown {
		all.Quality = append(all.Quality, quality.label)
	}
	all.Audio = append(all.Audio, spoken(p.offers)...)
	putFirst(all.Audio, audio)
	putFirst(all.Subtitles, p.first.Subtitles)
	return all
}

func (c choices) form() map[string]any {
	seasons := make([]string, len(c.Seasons))
	for i, season := range c.Seasons {
		seasons[i] = strconv.Itoa(season)
	}
	fields := map[string]any{}
	for _, f := range []struct {
		name, title string
		values      []string
	}{
		{"title", "Title", c.Titles}, {"season", "Season", seasons}, {"quality", "Quality", c.Quality},
		{"audio", "Audio", c.Audio}, {"subtitles", "Subtitles", c.Subtitles},
	} {
		if len(f.values) > 0 {
			fields[f.name] = field(f.title, f.values, f.values[0])
		}
	}
	return object(fields)
}

func spoken(offers []offer) []string {
	var spoken []string
	for _, o := range offers {
		for _, language := range o.Languages {
			spoken = append(spoken, language.Name)
		}
	}
	slices.Sort(spoken)
	return slices.Compact(spoken)
}

// as returns value as list writes it, or value itself if it is not there.
func as(list []string, value string) string {
	for _, known := range list {
		if strings.EqualFold(known, value) {
			return known
		}
	}
	return value
}

// shown has every quality, described by the releases with the usual audio where there are any, and
// that audio. The first of both have to exist together, so that a yes to the form is enough: if
// the user said the audio, the quality follows, and otherwise any audio will do.
func (p proposal) shown() ([]quality, string) {
	all := p.qualities("")
	audio := p.first.Audio
	spoken := p.qualities(audioName(audio))
	if len(spoken) == 0 {
		return all, anyAudio
	}
	first := slices.IndexFunc(all, func(q quality) bool {
		return q.resolution == spoken[0].resolution
	})
	if first > 0 {
		if p.said.Audio == "" {
			return all, anyAudio
		}
		copy(all[1:first+1], all[:first])
		all[0] = spoken[0]
	}
	for i, q := range all {
		at := slices.IndexFunc(spoken, func(s quality) bool { return s.resolution == q.resolution })
		if at >= 0 {
			all[i] = spoken[at]
		}
	}
	return all, audio
}

func subtitles() []string {
	all := []string{usualSubtitles}
	for _, language := range bazarr.Languages {
		all = append(all, language.Name)
	}
	return all
}

// putFirst leaves list alone if value is not in it.
func putFirst(list []string, value string) {
	if at := slices.Index(list, value); at > 0 {
		copy(list[1:at+1], list[:at])
		list[0] = value
	}
}

// said refuses what no title could have, so that the client corrects it without the user.
func (in downloadInput) said() (servarr.Choice, error) {
	said := servarr.Choice{
		Audio: as([]string{anyAudio}, in.Audio), Subtitles: as(subtitles(), in.Subtitles),
	}
	if in.Quality != "" {
		resolution, ok := servarr.ParseResolution(in.Quality)
		if !ok {
			return said, problem("quality can be 720p, 1080p or 4K; leave it out to be asked")
		}
		said.Resolution = resolution
	}
	if known := subtitles(); in.Subtitles != "" && !slices.Contains(known, said.Subtitles) {
		return said, problem("subtitles can be: " + strings.Join(known, ", ") +
			"; leave it out to be asked")
	}
	return said, nil
}

// missing reports whether the user asked for something that no offer has.
func (p proposal) missing() bool {
	return !slices.ContainsFunc(p.qualities(audioName(p.said.Audio)), func(q quality) bool {
		return p.said.Resolution == 0 || p.said.Resolution == q.resolution
	})
}

// taken is the answer in a form that fits other titles too.
func (p proposal) taken(answer choice) servarr.Choice {
	answer = p.complete(answer)
	return servarr.Choice{
		Resolution: p.named(answer.Quality).resolution,
		Audio:      answer.Audio, Subtitles: answer.Subtitles,
	}
}

// complete has the first of the choices for what the answer leaves out, and the others in the
// words of the choices.
func (p proposal) complete(answer choice) choice {
	all := p.choices()
	return choice{
		Quality:   cmp.Or(p.named(answer.Quality).label, answer.Quality, all.Quality[0]),
		Audio:     cmp.Or(as(all.Audio, answer.Audio), all.Audio[0]),
		Subtitles: cmp.Or(as(all.Subtitles, answer.Subtitles), all.Subtitles[0]),
	}
}

const maxReasons = 4

// reasons says why Radarr or Sonarr would not pick what is offered.
func (p proposal) reasons() []string {
	if !p.beyond {
		return nil
	}
	var reasons []string
	for _, quality := range p.qualities("") {
		for _, reason := range quality.offers[0].Rejections {
			if len(reasons) < maxReasons && !slices.Contains(reasons, string(reason)) {
				reasons = append(reasons, string(reason))
			}
		}
	}
	return reasons
}

// quality is a resolution with the releases that it means.
type quality struct {
	name       string // Such as "1080p".
	label      string // With the size and more.
	resolution int    // Some episodes may only exist in a lower one.
	offers     []offer
}

// named finds one of the choices, or nothing. The name is enough, since assistants shorten the
// label for their own question.
func (p proposal) named(answer string) quality {
	resolution, _ := servarr.ParseResolution(answer)
	shown, _ := p.shown()
	for _, q := range shown {
		if answer == q.label || strings.EqualFold(answer, q.name) ||
			resolution > 0 && resolution == q.resolution {
			return q
		}
	}
	return quality{}
}

// qualities starts with the one of p.first or, if that is missing, the closest below it. The
// others follow from the best on.
func (p proposal) qualities(audio string) []quality {
	var resolutions []int
	for _, o := range p.offers {
		if o.speaks(audio) {
			resolutions = append(resolutions, o.Quality.Resolution)
		}
	}
	slices.Sort(resolutions)
	resolutions = slices.Compact(resolutions)
	slices.Reverse(resolutions)
	wanted := cmp.Or(p.first.Resolution, servarr.DefaultResolution)
	first := slices.IndexFunc(resolutions, func(r int) bool { return r <= wanted })
	if first < 0 {
		first = len(resolutions) - 1
	}
	if first > 0 {
		preferred := resolutions[first]
		resolutions = slices.Insert(slices.Delete(resolutions, first, first+1), 0, preferred)
	}
	qualities := make([]quality, len(resolutions))
	for i, resolution := range resolutions {
		offers := best(p.offers, resolution, audio)
		name := "Unknown quality"
		if resolution > 0 {
			name = servarr.ResolutionName(resolution)
		}
		qualities[i] = quality{name, p.label(name, offers), resolution, offers}
	}
	return qualities
}

func (p proposal) label(name string, offers []offer) string {
	size, seeders := int64(0), offers[0].Seeders
	for _, o := range offers {
		size += o.Size
		seeders = min(seeders, o.Seeders)
	}
	if count := countEpisodes(offers); p.wanted.kind == series && count == 1 {
		name += ", 1 episode"
	} else if p.wanted.kind == series {
		name += fmt.Sprintf(", %d episodes", count)
	}
	if len(offers) == 1 {
		return fmt.Sprintf("%s: %s, %d seeders", name, formatSize(size), seeders)
	}
	return fmt.Sprintf("%s: %s in %d downloads, at least %d seeders each",
		name, formatSize(size), len(offers), seeders)
}

// best covers the most episodes with releases that are no better than resolution, and with a lower
// one only where that is missing. Among equals it takes the first of each episode, since Radarr
// and Sonarr list the best first.
func best(offers []offer, resolution int, audio string) []offer {
	offers = slices.SortedStableFunc(slices.Values(offers), func(a, b offer) int {
		return b.Quality.Resolution - a.Quality.Resolution
	})
	chosen := fill(nil, offers, resolution, audio)
	most := countEpisodes(chosen)
	for _, pack := range offers {
		// A lower one alone would not be what the label says.
		if len(pack.episodes) < 2 || pack.Quality.Resolution != resolution || !pack.speaks(audio) {
			continue
		}
		around := fill([]offer{pack}, offers, resolution, audio)
		if count := countEpisodes(around); count > most {
			chosen, most = around, count
		}
	}
	return chosen
}

func countEpisodes(offers []offer) int {
	count := 0
	for _, o := range offers {
		count += len(o.episodes)
	}
	return count
}

// fill adds the first release of each episode that chosen lacks.
func fill(chosen, offers []offer, resolution int, audio string) []offer {
	covered := map[int]bool{}
	for _, o := range chosen {
		for _, number := range o.episodes {
			covered[number] = true
		}
	}
	for _, o := range offers {
		overlaps := slices.ContainsFunc(o.episodes, func(number int) bool {
			return covered[number]
		})
		if overlaps || o.Quality.Resolution > resolution || !o.speaks(audio) {
			continue
		}
		chosen = append(chosen, o)
		for _, number := range o.episodes {
			covered[number] = true
		}
	}
	return chosen
}

func (o offer) speaks(audio string) bool {
	return audio == "" || slices.Contains(o.Languages, servarr.Language{Name: audio})
}

// pick returns what the user chose to download, and the subtitles for it, if any.
func (p proposal) pick(c choice) ([]offer, *bazarr.Language, error) {
	all := p.choices()
	c = p.complete(c)
	if !slices.Contains(all.Quality, c.Quality) || !slices.Contains(all.Audio, c.Audio) ||
		!slices.Contains(all.Subtitles, c.Subtitles) {
		return nil, nil, problem("the answer is none of the choices, so nothing was started; " +
			"copy the text of a choice exactly")
	}
	chosen, err := p.pickOffers(p.named(c.Quality), audioName(c.Audio))
	if err != nil {
		return nil, nil, err
	}
	for _, language := range bazarr.Languages {
		if language.Name == c.Subtitles {
			return chosen, &language, nil
		}
	}
	return chosen, nil, nil
}

// pickOffers does not replace the quality that the user chose with another to get the audio.
func (p proposal) pickOffers(wanted quality, audio string) ([]offer, error) {
	text := "no release has that quality with that audio, so nothing was started. " +
		"With that audio there is:"
	for _, quality := range p.qualities(audio) {
		if quality.resolution == wanted.resolution {
			return quality.offers, nil
		}
		text += "\n" + quality.label
	}
	return nil, problem(text + "\nAsk the user, then call download again.")
}

// qualityNames has all that the user can ask for, with first at the top.
func qualityNames(first int) []string {
	names := []string{"1080p", "720p", "4K"}
	putFirst(names, servarr.ResolutionName(first))
	return names
}
