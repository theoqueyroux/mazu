package servarr

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/theoqueyroux/mazu/internal/api"
)

// Release is one download that an indexer offers for a title.
type Release struct {
	GUID      string // Identifies the release within its indexer; opaque.
	IndexerID int
	Indexer   Untrusted
	Group     Untrusted `json:"releaseGroup"` // Who made it, or empty.
	Title     Untrusted
	Quality   Quality
	Size      int64
	Seeders   int
	InfoHash  string // Empty if the indexer does not tell it.
	// DownloadURL has the key of Prowlarr, so it never shows.
	DownloadURL string
	Languages   []Language
	FullSeason  bool        // Sonarr only.
	Episodes    []int       `json:"mappedEpisodeNumbers"` // Sonarr only.
	Rejections  []Untrusted // Why an automatic search would not pick it.

	// The title that the app recognises in the release, zero for none. It can be another one
	// than was searched for, and a download then goes there.
	MovieID       int   `json:"mappedMovieId"`      // Radarr only.
	SeriesID      int   `json:"mappedSeriesId"`     // Sonarr only.
	SeasonNumber  int   `json:"mappedSeasonNumber"` // Sonarr only.
	SeasonNumbers []int // Every season in the name. Sonarr only.

	QualityWeight, CustomFormatScore int // What the app compares first.
}

// NoSeeders is the refusal of a release that nobody shares, as far as its indexer knows.
const NoSeeders = "no seeders"

// Refusal says in short why the app would not pick a release that it can download and import all
// the same. It is empty if there is no such reason, or another one too.
func (r Release) Refusal() string {
	reason := ""
	for _, rejection := range r.Rejections {
		text := string(rejection)
		switch {
		case WantsOriginal(rejection):
		case strings.HasPrefix(text, "Not enough seeders: 0."):
			if reason == "" {
				reason = NoSeeders
			}
		case strings.Contains(text, " is larger than maximum allowed "):
			reason = "too large"
		case strings.Contains(text, " is smaller than minimum allowed "):
			reason = "too small"
		case text == "Release is blocklisted":
			reason = "on the blocklist"
		case strings.HasPrefix(text, "Hardcode subs found: "):
			reason = "burned-in subtitles"
		// Radarr imports no copy of a whole disc.
		case !strings.HasSuffix(text, " is not wanted in profile") ||
			r.Quality.Name == "BR-DISK" || r.Quality.Name == "DVD-R":
			return ""
		case strings.Contains(r.Quality.Name, "Remux"):
			reason = "remux"
		case r.Quality.Resolution < minResolution:
			reason = "low resolution"
		default:
			return ""
		}
	}
	return reason
}

// MergeReleases joins what several searches for parts of a season found, each best first, in the
// order that Sonarr would give them together.
func MergeReleases(lists ...[]Release) []Release {
	type key struct {
		guid    string
		indexer int
	}
	var all []Release
	known := map[key]int{}
	for _, release := range slices.Concat(lists...) {
		// A search for one episode refuses the others and the whole season, which are wanted here.
		release.Rejections = slices.DeleteFunc(release.Rejections, func(rejection Untrusted) bool {
			return rejection == "Full season pack" ||
				strings.HasPrefix(string(rejection), "Episode wasn't requested")
		})
		id := key{release.GUID, release.IndexerID}
		if i, ok := known[id]; !ok {
			known[id] = len(all)
			all = append(all, release)
		} else if len(release.Rejections) < len(all[i].Rejections) {
			all[i] = release
		}
	}
	slices.SortStableFunc(all, func(a, b Release) int {
		full := 0
		if a.FullSeason != b.FullSeason {
			full = 1
			if a.FullSeason {
				full = -1
			}
		}
		return cmp.Or(cmp.Compare(b.QualityWeight/100, a.QualityWeight/100), // The rest is a revision.
			cmp.Compare(b.CustomFormatScore, a.CustomFormatScore), full,
			cmp.Compare(len(b.Episodes), len(a.Episodes)))
	})
	return all
}

// IsDub reports whether only the missing original language keeps Radarr from picking the release.
func (r Release) IsDub() bool {
	return len(r.Rejections) == 1 && WantsOriginal(r.Rejections[0])
}

// WantsOriginal reports whether Radarr rejects a release for lacking the original language of the
// film, which its API only tells in words.
func WantsOriginal(rejection Untrusted) bool {
	return strings.HasPrefix(string(rejection), "Original Language (") &&
		strings.Contains(string(rejection), " is wanted, but found ")
}

// Language is one that the app recognises in the name of a release.
type Language struct{ Name string }

// Quality has a name such as "Bluray-1080p", which the API nests in two objects.
type Quality struct {
	Name       string
	Resolution int // Zero when it is unknown.
	Source     string
}

// isBluray knows "bluray" of both apps and "blurayRaw" of Sonarr. Radarr marks whole copies with a
// modifier instead.
func isBluray(source string) bool { return strings.HasPrefix(source, "bluray") }

// UnmarshalJSON takes it out of the nested objects.
func (q *Quality) UnmarshalJSON(text []byte) error {
	type quality Quality // Without this method.
	var nested struct{ Quality quality }
	err := json.Unmarshal(text, &nested)
	*q = Quality(nested.Quality)
	return err
}

// ErrNotListed means that a download started, but may not be in the queue yet.
var ErrNotListed = errors.New("the download started, but the queue could not be refreshed")

// ErrGone means that nothing started, as the indexer no longer offers the same release.
var ErrGone = errors.New("the indexer no longer offers the same release")

// grab downloads a release. The app forgets the releases it listed when it stops and
// after half an hour, so the search runs again when it does not know this one. The queue,
// and so Activity, holds the download when grab returns without ErrNotListed.
func (l *library) grab(
	ctx context.Context, titleID int, release Release, search func() ([]Release, error),
) error {
	body := map[string]any{
		"guid": release.GUID, "indexerId": release.IndexerID, l.titleID: titleID,
	}
	err := l.api.Do(ctx, http.MethodPost, "/release", body, nil)
	if e, ok := errors.AsType[*api.StatusError](err); ok && e.Code == http.StatusNotFound {
		offered, searchError := search()
		if searchError != nil {
			return searchError
		}
		if !slices.ContainsFunc(offered, release.same) {
			return ErrGone
		}
		err = l.api.Do(ctx, http.MethodPost, "/release", body, nil)
	}
	if err != nil {
		return err
	}
	if err := l.runToEnd(ctx, refreshDownloads, nil); err != nil {
		return fmt.Errorf("%w: %w", ErrNotListed, err)
	}
	return nil
}

// same reports whether other is still what the user agreed to.
func (r Release) same(other Release) bool {
	return r.GUID == other.GUID && r.IndexerID == other.IndexerID && r.Title == other.Title &&
		r.Size == other.Size && r.MovieID == other.MovieID && r.SeriesID == other.SeriesID &&
		r.SeasonNumber == other.SeasonNumber && slices.Equal(r.Episodes, other.Episodes)
}

// Site is the ID of the indexer in Prowlarr, or zero. IndexerID is the one in Radarr or Sonarr.
func (r Release) Site() int {
	path, _ := strings.CutPrefix(r.DownloadURL, prowlarrAddress+"/")
	id, _, _ := strings.Cut(path, "/")
	site, _ := strconv.Atoi(id)
	return site
}
