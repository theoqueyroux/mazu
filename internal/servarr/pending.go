package servarr

import (
	"context"
	"net/url"
	"time"
)

const (
	// missingInterval is how often to look again for something that should exist by now.
	missingInterval = 6 * time.Hour
	// releaseDelay is how long after an episode airs its releases start to appear.
	releaseDelay = time.Hour
	// unreleasedInterval is how often to look for a film that is not out yet.
	unreleasedInterval = 24 * time.Hour
	// announcedInterval is how often to ask whether a followed series has a new season.
	announcedInterval = 24 * time.Hour
)

// Check reads the newest releases, then starts a search for everything missing. Prowlarr
// and qBittorrent must be awake until the app is idle again.
func (r *Radarr) Check(ctx context.Context) error {
	if err := r.syncRSS(ctx); err != nil {
		return err
	}
	_, err := r.run(ctx, "MissingMoviesSearch", nil)
	return err
}

// Check does for episodes what Radarr's does for films. Before that, it asks for new episodes of
// the followed series: Sonarr does so every 12 hours, but may not be awake then.
func (s *Sonarr) Check(ctx context.Context) error {
	followed, _, err := s.expected(ctx)
	if err != nil {
		return err
	}
	if len(followed) > 0 {
		wanted := map[string]any{"seriesIds": followed}
		if err := s.runToEnd(ctx, s.refresh, wanted); err != nil {
			return err
		}
	}
	if err := s.syncRSS(ctx); err != nil {
		return err
	}
	_, err = s.run(ctx, "MissingEpisodeSearch", map[string]any{"monitored": true})
	return err
}

// syncRSS waits for the end: run together with a search, both would grab the same release.
func (l *library) syncRSS(ctx context.Context) error {
	return l.runToEnd(ctx, "RssSync", nil)
}

// RefreshDownloads imports what qBittorrent finished, which the app only looks for once a
// minute by itself.
func (l *library) RefreshDownloads(ctx context.Context) error {
	_, err := l.run(ctx, refreshDownloads, nil)
	return err
}

// NextCheck returns when Radarr should look for films again, or zero if it waits for none.
func (r *Radarr) NextCheck(ctx context.Context) (time.Time, error) {
	query := url.Values{"monitored": {"true"}}
	movies, err := all[Movie](ctx, &r.app, "/wanted/missing", query)
	if err != nil || len(movies) == 0 {
		return time.Time{}, err
	}
	for _, movie := range movies {
		if movie.IsAvailable {
			return time.Now().Add(missingInterval), nil
		}
	}
	return time.Now().Add(unreleasedInterval), nil
}

// NextCheck returns when Sonarr should look for episodes again, or zero if it waits for none.
func (s *Sonarr) NextCheck(ctx context.Context) (time.Time, error) {
	missing, err := s.Missing(ctx)
	if err != nil {
		return time.Time{}, err
	}
	followed, airing, err := s.expected(ctx)
	if err != nil {
		return time.Time{}, err
	}
	retry := time.Now().Add(missingInterval)
	switch {
	case missing > 0 && (airing.IsZero() || retry.Before(airing.Add(releaseDelay))):
		return retry, nil
	case airing.IsZero() && len(followed) > 0:
		return time.Now().Add(announcedInterval), nil
	case airing.IsZero():
		return time.Time{}, nil
	default:
		return airing.Add(releaseDelay), nil
	}
}
