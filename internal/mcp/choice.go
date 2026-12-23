package mcp

import (
	"fmt"
	"slices"

	"github.com/theoqueyroux/pira/internal/bazarr"
	"github.com/theoqueyroux/pira/internal/servarr"
)

const (
	anyAudio       = "Any"
	usualSubtitles = "As set in Bazarr"
)

// choices are the answers that the user can pick. The first of each is the usual one.
type choices struct {
	Quality   []string `json:"quality" jsonschema:"with the release that Radarr or Sonarr prefer"`
	Audio     []string `json:"audio" jsonschema:"a guess from the names of the releases"`
	Subtitles []string `json:"subtitles" jsonschema:"looked for after the import; may not exist"`
}

// choice has one entry of each of the choices, or nothing for the usual one.
type choice struct {
	Quality   string `json:"quality,omitempty"`
	Audio     string `json:"audio,omitempty"`
	Subtitles string `json:"subtitles,omitempty"`
}

func (c choice) wantedAudio() string {
	if c.Audio == anyAudio {
		return ""
	}
	return c.Audio
}

func (p proposal) choices() choices {
	all := choices{Audio: []string{anyAudio}, Subtitles: []string{usualSubtitles}}
	for _, quality := range p.qualities("") {
		all.Quality = append(all.Quality, quality.label)
	}
	var spoken []string
	for _, o := range p.offers {
		for _, language := range o.Languages {
			spoken = append(spoken, language.Name)
		}
	}
	slices.Sort(spoken)
	all.Audio = append(all.Audio, slices.Compact(spoken)...)
	for _, language := range bazarr.Languages {
		all.Subtitles = append(all.Subtitles, language.Name)
	}
	return all
}

// quality is a resolution with the releases that it means.
type quality struct {
	label  string
	offers []offer
}

// qualities puts the user's usual one first, then the others from the best on.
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
	usual := slices.IndexFunc(resolutions, func(r int) bool { return r <= p.usual.Resolution })
	if usual > 0 {
		preferred := resolutions[usual]
		resolutions = slices.Insert(slices.Delete(resolutions, usual, usual+1), 0, preferred)
	}
	qualities := make([]quality, len(resolutions))
	for i, resolution := range resolutions {
		offers := best(p.offers, resolution, audio)
		qualities[i] = quality{p.label(resolution, offers), offers}
	}
	return qualities
}

func (p proposal) label(resolution int, offers []offer) string {
	size, seeders, over := int64(0), offers[0].Seeders, ""
	episodes := 0
	for _, o := range offers {
		size += o.Size
		seeders = min(seeders, o.Seeders)
		episodes += len(o.episodes)
		if o.over(p.usual.MaxBytes()) {
			over = ", over the size limit"
		}
	}
	name := "Unknown quality"
	if resolution > 0 {
		name = servarr.Preference{Resolution: resolution}.Quality()
	}
	if p.wanted.kind == series {
		name += fmt.Sprintf(", %d episodes", episodes)
	}
	if len(offers) == 1 {
		return fmt.Sprintf("%s: %s, %d seeders%s", name, formatSize(size), seeders, over)
	}
	return fmt.Sprintf("%s: %s in %d downloads, at least %d seeders each%s",
		name, formatSize(size), len(offers), seeders, over)
}

// best takes the first release of each episode that is no better than resolution, since Radarr
// and Sonarr list the best first.
func best(offers []offer, resolution int, audio string) []offer {
	var chosen []offer
	covered := map[int]bool{}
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
	if c.Quality == "" {
		c.Quality = all.Quality[0]
	}
	index := slices.Index(all.Quality, c.Quality)
	if index < 0 || c.Audio != "" && !slices.Contains(all.Audio, c.Audio) ||
		c.Subtitles != "" && !slices.Contains(all.Subtitles, c.Subtitles) {
		return nil, nil, problem("the answer is none of the choices, so nothing was started; " +
			"copy the text of a choice exactly")
	}
	chosen, err := p.pickOffers(index, c.wantedAudio())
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
func (p proposal) pickOffers(index int, audio string) ([]offer, error) {
	chosen := p.qualities("")[index].offers
	if audio == "" {
		return chosen, nil
	}
	resolution := chosen[0].Quality.Resolution
	text := "no release has that quality with that audio, so nothing was started. " +
		"With that audio there is:"
	for _, quality := range p.qualities(audio) {
		if quality.offers[0].Quality.Resolution == resolution {
			return quality.offers, nil
		}
		text += "\n" + quality.label
	}
	return nil, problem(text + "\nAsk the user, then call download again.")
}
