package mcp

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

// Every line has to start exactly the releases that it describes, and Enter what a yes did.
func TestWhatIsPickedFromTheListStarts(t *testing.T) {
	add := func(name string, resolution int, source string, episodes ...int) offer {
		o := newOffer(name, false, episodes...)
		o.Quality.Resolution, o.Quality.Source = resolution, source
		o.Languages = []servarr.Language{{Name: "English"}}
		return o
	}
	dub := add("dub.x265.WEB-DL", 1080, "webdl", 0)
	dub.dub, dub.Languages = true, []servarr.Language{{Name: "French"}}
	tests := []struct {
		name   string
		wanted target
		offers []offer
		audio  string
		kept   servarr.Choice
		want   []string
	}{
		{"film", target{kind: film}, []offer{
			add("a.x264.WEB-DL", 1080, "webdl", 0), add("b.x264.WEB-DL", 1080, "webdl", 0),
			add("c", 1080, "webdl", 0), add("d.x265.BluRay", 1080, "bluray", 0),
			add("e.HEVC", 2160, "webdl", 0), dub,
		}, "", servarr.Choice{}, []string{
			"1080p x264 no Blu-ray: a.x264.WEB-DL", "1080p x264 no Blu-ray: b.x264.WEB-DL",
			"1080p codec ? source ?: c", "1080p x265 Blu-ray: d.x265.BluRay",
			"4K x265 source ?: e.HEVC",
		}},
		{"dub", target{kind: film}, []offer{add("a.x264", 1080, "webdl", 0), dub}, "French",
			servarr.Choice{},
			[]string{"1080p x265 no Blu-ray: dub.x265.WEB-DL"}},
		{"season", target{kind: series, season: 1}, []offer{
			add("one.x264.HDTV", 1080, "television", 1), add("two.x265.HDTV", 1080, "television", 2),
			add("pack.x264.BluRay", 1080, "bluray", 1, 2), add("two.x265.WEB-DL", 2160, "web", 2),
		}, "", servarr.Choice{}, []string{
			"1080p mixed no Blu-ray: one.x264.HDTV two.x265.HDTV",
			"1080p x264 no Blu-ray: one.x264.HDTV", "1080p x265 no Blu-ray: two.x265.HDTV",
			"1080p x264 Blu-ray: pack.x264.BluRay",
			"4K or lower mixed no Blu-ray: two.x265.WEB-DL one.x264.HDTV",
			"4K x265 no Blu-ray: two.x265.WEB-DL",
		}},
		{"kept codec", target{kind: film}, []offer{
			add("a.x264", 1080, "webdl", 0), add("b.x265", 1080, "webdl", 0),
		}, "", servarr.Choice{Codec: servarr.X265}, []string{
			"1080p x265 source ?: b.x265", "1080p x264 source ?: a.x264",
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := proposal{wanted: test.wanted, offers: test.offers, kept: test.kept}
			p.said.Audio, p.first.Audio = test.audio, test.audio
			var got []string
			for line := 0; line == 0 || line < len(got); line++ {
				answers := []int{1, line, 0} // Change torrent, a line of the list, and yes.
				agreed, answer, err := p.confirm(t.Context(), io.Discard,
					func(_ context.Context, question string, options []string, _ ...string) (int, error) {
						next := answers[0]
						answers = answers[1:]
						if !strings.HasSuffix(question, "\ntorrent:") {
							return next, nil
						}
						if line == 0 {
							got = make([]string, len(options))
						}
						facts, _, _ := strings.Cut(options[line], "0 kB")
						got[line] = strings.Join(strings.Fields(facts), " ")
						return next, nil
					})
				if err != nil {
					t.Fatal(err)
				}
				chosen, _, err := agreed.pick(answer)
				if err != nil {
					t.Fatal(err)
				}
				names := make([]string, len(chosen))
				for i, o := range chosen {
					names[i] = o.GUID
				}
				if keeps := agreed.taken(answer).Codec; line == 0 && keeps != test.kept.Codec ||
					line > 0 && keeps != "" {
					t.Errorf("line %d: the title keeps to %q", line+1, keeps)
				}
				got[line] = fmt.Sprintf("%s: %s", got[line], strings.Join(names, " "))
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
			usual, _, err := p.pick(choice{})
			if test.kept.Codec == "" && err == nil && len(usual) == 1 &&
				!strings.HasSuffix(got[0], ": "+usual[0].GUID) {
				t.Errorf("Enter starts %s, not %s", got[0], usual[0].GUID)
			}
		})
	}
}

// The filter replaces a menu for the audio, so the list names a dub, which nobody gets unasked.
func TestADubIsPickedFromTheList(t *testing.T) {
	const isDub = "Original Language (English) is wanted, but found French"
	original, dub := newOffer("original", false, 0), newOffer("dub", false, 0)
	original.Languages = []servarr.Language{{Name: "English"}}
	dub.Languages, dub.Rejections = []servarr.Language{{Name: "French"}}, []servarr.Untrusted{isDub}
	dub.IndexerID = 2 // The short list has the best of each.
	dead := newOffer("dead", true, 0)
	dead.Quality.Resolution, dead.Seeders = 2160, 0
	listed := []offer{dub, original, dead}
	offers, _, err := choose(listed, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, last := range []string{"", "French"} {
		p := proposal{wanted: target{kind: film}, offers: offers, listed: listed}
		p.title.original, p.first.Audio = servarr.Language{Name: "English"}, last
		for line, want := range []string{"original Any", "dub French"} {
			answers := []int{1, line, 0}
			agreed, answer, err := p.confirm(t.Context(), io.Discard,
				func(_ context.Context, question string, options []string, _ ...string) (int, error) {
					next := answers[0]
					answers = answers[1:]
					if counts, _, ok := strings.Cut(question, "\ntorrent:"); ok &&
						(counts != "4K: 1 left out   1080p: 1   720p: none" ||
							strings.Contains(options[0], "English") ||
							!strings.Contains(options[1], "French")) {
						t.Errorf("got %s\n%s", counts, strings.Join(options, "\n"))
					}
					return next, nil
				})
			if err != nil {
				t.Fatal(err)
			}
			chosen, _, err := agreed.pick(answer)
			if err != nil || len(chosen) != 1 {
				t.Fatalf("got %v and error %v", chosen, err)
			}
			if got := chosen[0].GUID + " " + agreed.taken(answer).Audio; got != want {
				t.Errorf("after %q, line %d starts %s, not %s", last, line+1, got, want)
			}
		}
	}
}

// What Radarr or Sonarr refuse must not pass for what they would pick.
func TestShortListOfTorrents(t *testing.T) {
	var offers []offer
	for i := range maxLines + 2 {
		offers = append(offers, newOffer(fmt.Sprint(i), false, 0))
	}
	small := newOffer("small", false, 0)
	small.Quality.Resolution = 720
	remux, full := newOffer("remux", true, 0), newOffer("full disk", true, 0)
	remux.Quality.Name = "Remux-1080p"
	remux.Rejections = []servarr.Untrusted{"Remux-1080p is not wanted in profile"}
	full.Rejections = append(remux.Rejections, "Importing after download will exceed available "+
		"disk space")
	offers = append(offers, small)
	p := proposal{
		wanted: target{kind: film}, offers: offers, listed: append(slices.Clone(offers), remux, full),
	}
	bundles, _ := p.bundles("")
	last := bundles[len(bundles)-1]
	if len(bundles) != len(offers)+1 || last.refused != "remux" || last.offers[0].GUID != "remux" {
		t.Errorf("%d lines, the last one is %+v", len(bundles), last)
	}
	few := shortList(bundles)
	if len(few) != maxLines || bundles[few[maxLines-1]].offers[0].GUID != "small" {
		t.Errorf("the short list has %v", few)
	}
}

// An indexer whose torrents are all refused once vanished without a word.
func TestEveryIndexerIsListed(t *testing.T) {
	var offers []offer
	for i := range maxLines + 2 {
		offers = append(offers, newOffer(fmt.Sprint(i), false, 0))
	}
	dub, dead := newOffer("dub", false, 0), newOffer("dead", true, 0)
	dub.IndexerID, dead.IndexerID, dead.Seeders = 2, 2, 0
	dub.Rejections = []servarr.Untrusted{"Original Language (English) is wanted, but found French"}
	p := proposal{
		wanted: target{kind: film}, offers: offers, listed: append(slices.Clone(offers), dub, dead),
	}
	bundles, _ := p.bundles("")
	few := shortList(bundles)
	last := bundles[few[len(few)-1]]
	if len(bundles) != len(offers)+1 || last.offers[0].GUID != "dub" ||
		last.refused != "no original audio" {
		t.Errorf("%d lines, and the short list ends with %+v", len(bundles), last)
	}
	if got := p.omissions(""); !slices.Equal(got, []omission{{"refused for another reason", 1}}) {
		t.Errorf("left out: %v", got)
	}
}

// Indexers can be wrong about who shares a torrent, so one without seeders can still be picked.
func TestTorrentsWithoutSeedersComeLast(t *testing.T) {
	dead, remux := newOffer("dead", false, 0), newOffer("remux", false, 0)
	dead.IndexerID, remux.IndexerID = 2, 3 // The short list has the best of each.
	dead.Seeders, dead.Rejections = 0, []servarr.Untrusted{"Not enough seeders: 0. Minimum seeders: 1"}
	remux.Quality.Name = "Remux-1080p"
	remux.Rejections = []servarr.Untrusted{"Remux-1080p is not wanted in profile"}
	listed := []offer{dead, remux, newOffer("usual", false, 0)}
	offers, _, err := choose(listed, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := proposal{wanted: target{kind: film}, offers: offers, listed: listed}
	answers := []int{1, 2, 0} // Change torrent, the last line, and yes.
	agreed, answer, err := p.confirm(t.Context(), io.Discard,
		func(_ context.Context, question string, options []string, _ ...string) (int, error) {
			next := answers[0]
			answers = answers[1:]
			if strings.HasSuffix(question, "\ntorrent:") &&
				(len(options) != 3 || !strings.Contains(options[2], "seeders: 0")) {
				t.Errorf("got\n%s", strings.Join(options, "\n"))
			}
			return next, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if chosen, _, err := agreed.pick(answer); err != nil || chosen[0].GUID != "dead" {
		t.Errorf("starts %v, with error %v", chosen, err)
	}
}
