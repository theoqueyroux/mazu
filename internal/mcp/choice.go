package mcp

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	anyAudio       = "Any"
	usualSubtitles = "As set in Bazarr"
	unknownQuality = "Unknown quality"
)

// choice is what the user picked, with nothing for the usual one.
type choice struct {
	Quality, Audio, Subtitles string
}

// audioName is empty if every language will do.
func audioName(answer string) string {
	if answer == anyAudio {
		return ""
	}
	return answer
}

// question tells what a yes downloads.
func (p proposal) question() question {
	first := p.complete(choice{})
	offers := p.named(first.Quality, audioName(first.Audio)).offers
	size, seeders := total(offers)
	rows := []row{{"season", ""}, {"episodes", joinEpisodes(p.title.episodes)}}
	about := formatSize(size)
	if p.wanted.kind == series {
		rows[0].value = joinEpisodes(append([]int{p.wanted.season}, p.more...))
		about = fmt.Sprintf("%s, episodes: %d", about, countEpisodes(offers))
	}
	if len(p.more) > 0 {
		about += ", " + part(p.wanted.season, nil)
	}
	rows = append(rows, row{"quality", p.limited(first.Quality) + "  " + about},
		row{"audio", first.Audio}, row{"subtitles", ifFound(p.shownSubtitles(first.Subtitles))})
	if seeders < fewSeeders {
		rows = append(rows, row{"seeders", fmt.Sprintf(
			"%d, so it can be slow or never finish", seeders)})
	}
	if reasons := p.reasons(); len(reasons) > 0 {
		rows = append(rows, row{"drawback", fmt.Sprintf("%q", strings.Join(reasons, "; "))})
	}
	if p.missing() {
		text := "not all that you asked for exists"
		if wanted := servarr.ResolutionName(p.said.Resolution); p.said.Resolution != 0 &&
			p.named(wanted, "").name == "" {
			text = "there is no " + p.limited(wanted)
		}
		rows = append(rows, row{"missing", text})
	}
	return question{
		Question: card(heading(p.title.name, p.title.year), rows, askDownload), Header: "Download",
		Options: yesOrNo("start the download"),
	}
}

// limited adds to a quality what else its releases are, because the user wants it so.
func (p proposal) limited(name string) string {
	return strings.Join(append([]string{name}, p.first.Limits()...), ", ")
}

const askDownload = "Download? To change something, type it."

func total(offers []offer) (size int64, seeders int) {
	seeders = offers[0].Seeders
	for _, o := range offers {
		size += o.Size
		seeders = min(seeders, o.Seeders)
	}
	return size, seeders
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

// usual returns the quality and the audio to offer. They have to exist together, so that a yes is
// enough: if the user said the audio, the quality follows, and otherwise any audio will do. That of
// the last title is no reason to offer a dub.
func (p proposal) usual() (quality, string) {
	all, spoken := p.qualities(""), p.qualities(audioName(p.first.Audio))
	if p.first.Audio == "" || len(spoken) == 0 || p.said.Audio == "" &&
		(spoken[0].resolution != all[0].resolution || spoken[0].offers[0].dub) {
		return all[0], anyAudio
	}
	return spoken[0], p.first.Audio
}

func languageNames(languages bazarr.Set) []string {
	names := make([]string, len(languages))
	for i, language := range languages {
		names[i] = language.Name
	}
	return names
}

// namedSubtitles writes one or several languages in the words of mazu, or returns nothing if it
// does not know one.
func namedSubtitles(text string) string {
	text = strings.TrimSuffix(text, foundOnly) // Of a question that was copied.
	if strings.EqualFold(text, usualSubtitles) {
		return usualSubtitles
	}
	return bazarr.Parse(text).String()
}

func unknownSubtitles(before string) error {
	return problem("subtitles can be " + before + "one or several of these, such as \"English, " +
		"French\": " + strings.Join(languageNames(bazarr.Languages), ", "))
}

// said refuses what no title could have, so that the client corrects it without the user.
func (in downloadInput) said() (servarr.Choice, error) {
	said := servarr.Choice{
		Audio: as([]string{anyAudio}, in.Audio), Subtitles: namedSubtitles(in.Subtitles),
	}
	if in.Quality != "" {
		resolution, ok := servarr.ParseResolution(in.Quality)
		if !ok {
			return said, problem("quality can be 720p, 1080p or 4K; leave it out to be asked")
		}
		said.Resolution = resolution
	}
	if in.Source != "" {
		source, ok := servarr.ParseSource(in.Source)
		if !ok {
			return said, problem("source can be \"" + servarr.NoBluray + "\" or " +
				servarr.Any + "; leave it out if the user did not mention it")
		}
		said.Source = source
	}
	if in.Codec != "" {
		codec, ok := servarr.ParseCodec(in.Codec)
		if !ok {
			return said, problem("codec can be x265, x264 or Any; leave it out if the user did not " +
				"mention it")
		}
		said.Codec = codec
	}
	if in.Subtitles != "" && said.Subtitles == "" {
		return said, unknownSubtitles(usualSubtitles + ", or ")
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
		Resolution: p.find(answer).resolution,
		Audio:      answer.Audio, Subtitles: answer.Subtitles,
		Source: p.first.Source, Codec: p.first.Codec,
	}
}

// complete has the usual for what the answer leaves out, and the others in the words of mazu.
func (p proposal) complete(answer choice) choice {
	quality, audio := p.usual()
	answer.Audio = cmp.Or(as(p.audio(), answer.Audio), audio)
	return choice{
		Quality: cmp.Or(p.find(answer).name, answer.Quality, quality.name),
		Audio:   answer.Audio,
		Subtitles: cmp.Or(namedSubtitles(answer.Subtitles), answer.Subtitles, p.first.Subtitles,
			usualSubtitles),
	}
}

// audio lists what the user can pick, guessed from the names of the releases.
func (p proposal) audio() []string {
	return append([]string{anyAudio}, spoken(p.offers)...)
}

const maxReasons = 4

// reasons says why Radarr or Sonarr would not pick what is offered, or nothing if they would. A dub
// is no drawback for a user who asked for it.
func (p proposal) reasons() []string {
	if !p.beyond {
		return nil
	}
	var reasons []string
	qualities, asked := p.qualities(audioName(p.said.Audio)), audioName(p.said.Audio) != ""
	if len(qualities) == 0 {
		qualities, asked = p.qualities(""), false
	}
	for _, quality := range qualities {
		for _, reason := range quality.offers[0].Rejections {
			if asked && servarr.WantsOriginal(reason) {
				continue
			}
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

// find returns the quality of a complete answer, or the same one with other audio, or nothing.
func (p proposal) find(answer choice) quality {
	if q := p.named(answer.Quality, audioName(answer.Audio)); q.name != "" {
		return q
	}
	return p.named(answer.Quality, "")
}

// named finds a quality that is offered with this audio, or nothing.
func (p proposal) named(answer, audio string) quality {
	resolution, _ := servarr.ParseResolution(answer)
	for _, q := range p.qualities(audio) {
		if strings.EqualFold(answer, q.name) || resolution > 0 && resolution == q.resolution {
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
		name := unknownQuality
		if resolution > 0 {
			name = servarr.ResolutionName(resolution)
		}
		qualities[i] = quality{name, p.label(name, offers), resolution, offers}
	}
	return qualities
}

func (p proposal) label(name string, offers []offer) string {
	size, seeders := total(offers)
	name = p.limited(name)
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

// speaks reports whether the audio is there. If any will do, the original language is meant.
func (o offer) speaks(audio string) bool {
	return audio == "" && !o.dub || slices.Contains(o.Languages, servarr.Language{Name: audio})
}

// pick returns what the user chose to download, and the subtitles for it, if any.
func (p proposal) pick(c choice) ([]offer, bazarr.Set, error) {
	c = p.complete(c)
	wanted := p.find(c)
	if wanted.name == "" {
		text := "no release has this quality, so nothing was started. There is:"
		for _, quality := range p.qualities("") {
			text += "\n" + quality.label
		}
		return nil, nil, problem(text + "\nAsk the user, then call download again.")
	}
	if known := p.audio(); !slices.Contains(known, c.Audio) {
		return nil, nil, problem("no release has this audio, so nothing was started. There is: " +
			strings.Join(known, ", ") + ". Ask the user, then call download again.")
	}
	languages := bazarr.Parse(c.Subtitles)
	if p.own != nil && c.Subtitles == p.own.String() {
		languages = p.own // It can have one that only the user added to Bazarr.
	}
	if languages == nil && c.Subtitles != usualSubtitles {
		return nil, nil, unknownSubtitles(usualSubtitles + ", or ")
	}
	chosen, err := p.pickOffers(wanted, audioName(c.Audio))
	return chosen, languages, err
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
