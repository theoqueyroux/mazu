package servarr

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// Sonarr downloads series.
type Sonarr struct{ library }

// NewSonarr returns a client for the Sonarr at baseURL.
func NewSonarr(baseURL, key string) *Sonarr {
	return &Sonarr{library{
		app:           newApp(baseURL, "v3", key),
		root:          "/media/library/series",
		category:      "sonarr",
		categoryField: "tvCategory",
		titles:        "/series",
		titleID:       "seriesId",
		unknownItems:  "includeUnknownSeriesItems",
		files:         "/episodefile",
		refresh:       "RefreshSeries",
		isNew:         "isNewSeries",
	}}
}

// Configure does what it does for Radarr. An episode that the user deletes stays away: it would
// be missing, and what is missing gets downloaded.
func (s *Sonarr) Configure(ctx context.Context, login Login) error {
	if err := s.library.Configure(ctx, login); err != nil {
		return err
	}
	if err := s.merge(ctx, "/config/mediamanagement/1", map[string]any{
		"autoUnmonitorPreviouslyDownloadedEpisodes": true,
	}); err != nil {
		return fmt.Errorf("let deleted episodes go: %w", err)
	}
	return nil
}

// Series is a series, whether or not it is in the library.
type Series struct {
	ID         int // Zero when the series is not in the library.
	TVDBID     int
	Title      Untrusted
	Year       int
	Overview   Untrusted
	Seasons    []Season
	NextAiring time.Time // The next monitored episode; zero when none is announced.
	Ended      bool
	Monitored  bool
	Type       string `json:"seriesType"`
	Genres     []string
	NewItems   string `json:"monitorNewItems"` // Whether seasons announced later are monitored.
}

const (
	newItemsAll  = "all"
	newItemsNone = "none"
)

// Followed reports whether Sonarr downloads new episodes, also of seasons announced later.
func (s Series) Followed() bool {
	if !s.Monitored || s.NewItems != newItemsAll || len(s.Seasons) == 0 {
		return false
	}
	return slices.MaxFunc(s.Seasons, func(a, b Season) int { return a.Number - b.Number }).Monitored
}

// Season is one season of a series. Number 0 holds the specials.
type Season struct {
	Number     int `json:"seasonNumber"`
	Monitored  bool
	Statistics struct { // Only Series fills it, for a series in the library.
		Files    int `json:"episodeFileCount"`
		Episodes int `json:"totalEpisodeCount"`
	}
}

// Episode is one episode of a series in the library.
type Episode struct {
	ID      int
	Number  int `json:"episodeNumber"`
	HasFile bool
	Airs    time.Time `json:"airDateUtc"` // Zero when it is unknown.
}

// Lookup searches all series by text.
func (s *Sonarr) Lookup(ctx context.Context, text string) ([]Series, error) {
	var series []Series
	err := s.lookup(ctx, text, &series)
	return series, err
}

// Add puts a series in the library without looking for downloads, not even for seasons
// announced later, and returns its ID there and whether it is new.
func (s *Sonarr) Add(ctx context.Context, tvdbID, profileID int) (id int, added bool, err error) {
	options := func(show map[string]any) map[string]any {
		options := map[string]any{
			"monitorNewItems": newItemsNone,
			"seasonFolder":    true,
			"addOptions":      map[string]any{"monitor": "none"},
		}
		if genres, _ := show["genres"].([]any); slices.Contains(genres, any(animeGenre)) {
			options["seriesType"] = typeAnime
		}
		return options
	}
	return s.add(ctx, fmt.Sprintf("tvdb:%d", tvdbID), profileID, options)
}

const (
	animeGenre   = "Anime"
	typeAnime    = "anime"
	typeStandard = "standard"
)

// IsAnime reports whether Sonarr also looks for an episode by its number in the whole series, as
// the names of most anime releases have no season.
func (s Series) IsAnime() bool { return s.Type == typeAnime }

// MarkAnime corrects a series that was added as an ordinary one: Sonarr does not tell by itself.
func (s *Sonarr) MarkAnime(ctx context.Context, series *Series) error {
	if series.Type != typeStandard || !slices.Contains(series.Genres, animeGenre) {
		return nil
	}
	series.Type = typeAnime
	path := "/series/" + strconv.Itoa(series.ID)
	return s.merge(ctx, path, map[string]any{"seriesType": typeAnime})
}

// Follow makes Sonarr download the episodes that air from now on, and none that aired before.
func (s *Sonarr) Follow(ctx context.Context, seriesID int) error {
	profile, err := s.titleProfile(ctx, seriesID)
	if err != nil {
		return err
	}
	return s.monitor(ctx, seriesID, "future", map[string]any{
		"monitorNewItems": newItemsAll, "qualityProfileId": profile,
	})
}

// Unfollow makes Sonarr look for nothing of the series anymore.
func (s *Sonarr) Unfollow(ctx context.Context, seriesID int) error {
	return s.monitor(ctx, seriesID, "none", map[string]any{"monitorNewItems": newItemsNone})
}

// monitor sets which episodes Sonarr looks for, by one of its own names for them: changing the
// seasons one by one would also mark the episodes that aired before.
func (s *Sonarr) monitor(
	ctx context.Context, seriesID int, episodes string, settings map[string]any,
) error {
	if err := s.merge(ctx, "/series/"+strconv.Itoa(seriesID), settings); err != nil {
		return err
	}
	return s.api.Do(ctx, http.MethodPost, "/seasonpass", map[string]any{
		"series":            []map[string]any{{"id": seriesID, "monitored": episodes != "none"}},
		"monitoringOptions": map[string]any{"monitor": episodes},
	}, nil)
}

// FindSeries returns the series of the library with this ID, or ErrNoTitle.
func (s *Sonarr) FindSeries(ctx context.Context, tvdbID int) (Series, error) {
	var found []Series
	err := s.api.Get(ctx, "/series?tvdbId="+strconv.Itoa(tvdbID), &found)
	if err == nil && len(found) == 0 {
		err = ErrNoTitle
	}
	if err != nil {
		return Series{}, err
	}
	return found[0], nil
}

// AllSeries returns every series of the library.
func (s *Sonarr) AllSeries(ctx context.Context) ([]Series, error) {
	var series []Series
	err := s.api.Get(ctx, "/series", &series)
	return series, err
}

// Series returns a series of the library.
func (s *Sonarr) Series(ctx context.Context, seriesID int) (Series, error) {
	var series Series
	err := s.api.Get(ctx, "/series/"+strconv.Itoa(seriesID), &series)
	return series, err
}

// Episodes lists a season of a series in the library.
func (s *Sonarr) Episodes(ctx context.Context, seriesID, season int) ([]Episode, error) {
	var episodes []Episode
	path := fmt.Sprintf("/episode?seriesId=%d&seasonNumber=%d", seriesID, season)
	err := s.api.Get(ctx, path, &episodes)
	return episodes, err
}

// Releases asks every indexer what it has for the season, best first. It can take a
// minute, and Prowlarr must be awake.
func (s *Sonarr) Releases(ctx context.Context, seriesID, season int) ([]Release, error) {
	var releases []Release
	path := fmt.Sprintf("/release?seriesId=%d&seasonNumber=%d", seriesID, season)
	err := s.api.Get(ctx, path, &releases)
	return releases, err
}

// EpisodeReleases is Releases for one episode.
func (s *Sonarr) EpisodeReleases(ctx context.Context, episodeID int) ([]Release, error) {
	var releases []Release
	err := s.api.Get(ctx, "/release?episodeId="+strconv.Itoa(episodeID), &releases)
	return releases, err
}

// Grab downloads a release that search listed. Whether Sonarr looks for others stays the
// caller's choice. Prowlarr and qBittorrent must be awake.
func (s *Sonarr) Grab(
	ctx context.Context, seriesID int, release Release, search func() ([]Release, error),
) error {
	return s.grab(ctx, seriesID, release, search)
}

// Missing counts the monitored episodes without a file that have aired.
func (s *Sonarr) Missing(ctx context.Context) (int, error) {
	var episodes page[struct{}]
	err := s.api.Get(ctx, "/wanted/missing?monitored=true&pageSize=1", &episodes)
	return episodes.TotalRecords, err
}

// expected returns the series that can get new episodes, and when the next monitored one airs,
// which is zero when none is announced.
func (s *Sonarr) expected(ctx context.Context) (followed []int, next time.Time, err error) {
	series, err := s.AllSeries(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	for _, candidate := range series {
		if candidate.Followed() && !candidate.Ended {
			followed = append(followed, candidate.ID)
		}
		if !candidate.Monitored || candidate.NextAiring.IsZero() {
			continue
		}
		if next.IsZero() || candidate.NextAiring.Before(next) {
			next = candidate.NextAiring
		}
	}
	return followed, next, nil
}

// SearchMissing starts a search for every episode that Missing counts. Prowlarr and
// qBittorrent must be awake until Sonarr is idle again.
func (s *Sonarr) SearchMissing(ctx context.Context) error {
	_, err := s.run(ctx, "MissingEpisodeSearch", map[string]any{"monitored": true})
	return err
}
