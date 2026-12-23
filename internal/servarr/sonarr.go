package servarr

import (
	"context"
	"fmt"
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
		refresh:       "RefreshSeries",
		isNew:         "isNewSeries",
	}}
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
}

// Season is one season of a series. Number 0 holds the specials.
type Season struct {
	Number    int `json:"seasonNumber"`
	Monitored bool
}

// Episode is one episode of a series in the library.
type Episode struct {
	ID      int
	Number  int `json:"episodeNumber"`
	HasFile bool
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
	return s.add(ctx, fmt.Sprintf("tvdb:%d", tvdbID), profileID, map[string]any{
		"monitorNewItems": "none",
		"seasonFolder":    true,
		"addOptions":      map[string]any{"monitor": "none"},
	})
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

// Monitor decides whether Sonarr looks for the episodes of a season by itself.
func (s *Sonarr) Monitor(ctx context.Context, seriesID, season int, monitored bool) error {
	path := "/series/" + strconv.Itoa(seriesID)
	var series struct{ Seasons []map[string]any }
	if err := s.api.Get(ctx, path, &series); err != nil {
		return err
	}
	for _, candidate := range series.Seasons {
		if candidate["seasonNumber"] == float64(season) {
			candidate["monitored"] = monitored
			settings := map[string]any{"seasons": series.Seasons}
			if monitored {
				settings["monitored"] = true // Sonarr ignores the seasons otherwise.
			}
			return s.merge(ctx, path, settings)
		}
	}
	return fmt.Errorf("series %d has no season %d", seriesID, season)
}

// Releases asks every indexer what it has for the season, best first. It can take a
// minute, and Prowlarr must be awake.
func (s *Sonarr) Releases(ctx context.Context, seriesID, season int) ([]Release, error) {
	var releases []Release
	path := fmt.Sprintf("/release?seriesId=%d&seasonNumber=%d", seriesID, season)
	err := s.api.Get(ctx, path, &releases)
	return releases, err
}

// Grab downloads a release that Releases listed. Whether Sonarr looks for others stays the
// caller's choice. Prowlarr and qBittorrent must be awake.
func (s *Sonarr) Grab(ctx context.Context, seriesID, season int, release Release) error {
	search := func() ([]Release, error) { return s.Releases(ctx, seriesID, season) }
	return s.grab(ctx, seriesID, release, search)
}

// GrabBest monitors the season and starts a search that downloads the best releases.
// Prowlarr and qBittorrent must be awake until Sonarr is idle again.
func (s *Sonarr) GrabBest(ctx context.Context, seriesID, season int) error {
	if err := s.Monitor(ctx, seriesID, season, true); err != nil {
		return err
	}
	_, err := s.run(ctx, "SeasonSearch", map[string]any{
		"seriesId": seriesID, "seasonNumber": season,
	})
	return err
}

// Missing counts the monitored episodes without a file that have aired.
func (s *Sonarr) Missing(ctx context.Context) (int, error) {
	var episodes page[struct{}]
	err := s.api.Get(ctx, "/wanted/missing?monitored=true&pageSize=1", &episodes)
	return episodes.TotalRecords, err
}

// NextAiring returns when the next monitored episode airs, or zero when none is announced.
func (s *Sonarr) NextAiring(ctx context.Context) (time.Time, error) {
	var series []struct {
		Monitored  bool
		NextAiring time.Time
	}
	if err := s.api.Get(ctx, "/series", &series); err != nil {
		return time.Time{}, err
	}
	var next time.Time
	for _, candidate := range series {
		if !candidate.Monitored || candidate.NextAiring.IsZero() {
			continue
		}
		if next.IsZero() || candidate.NextAiring.Before(next) {
			next = candidate.NextAiring
		}
	}
	return next, nil
}

// SearchMissing starts a search for every episode that Missing counts. Prowlarr and
// qBittorrent must be awake until Sonarr is idle again.
func (s *Sonarr) SearchMissing(ctx context.Context) error {
	_, err := s.run(ctx, "MissingEpisodeSearch", map[string]any{"monitored": true})
	return err
}
