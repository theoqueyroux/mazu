package servarr

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// Radarr downloads films.
type Radarr struct{ library }

// NewRadarr returns a client for the Radarr at baseURL.
func NewRadarr(baseURL, key string) *Radarr {
	return &Radarr{library{
		app:           newApp(baseURL, "v3", key),
		root:          "/media/library/movies",
		category:      "radarr",
		categoryField: "movieCategory",
		titles:        "/movie",
		titleID:       "movieId",
		unknownItems:  "includeUnknownMovieItems",
		refresh:       "RefreshMovie",
		isNew:         "isNewMovie",
		events: map[string]any{
			"onDownload": true, "onUpgrade": true, "onRename": true,
			"onMovieDelete": true, "onMovieFileDelete": true,
		},
	}}
}

// Movie is a film, whether or not it is in the library.
type Movie struct {
	ID          int // Zero when the film is not in the library.
	TMDBID      int
	Title       Untrusted
	Year        int
	Overview    Untrusted
	Monitored   bool
	HasFile     bool
	IsAvailable bool // Whether it is released well enough to look for it.
}

// Lookup searches all films by text.
func (r *Radarr) Lookup(ctx context.Context, text string) ([]Movie, error) {
	var movies []Movie
	err := r.lookup(ctx, text, &movies)
	return movies, err
}

// Add puts a film in the library without looking for downloads and returns its ID there.
func (r *Radarr) Add(ctx context.Context, tmdbID, profileID int) (int, error) {
	return r.add(ctx, fmt.Sprintf("tmdb:%d", tmdbID), profileID, map[string]any{
		"monitored":           false,
		"minimumAvailability": "released",
	})
}

// Monitor decides whether Radarr looks for the film by itself.
func (r *Radarr) Monitor(ctx context.Context, movieID int, monitored bool) error {
	path := "/movie/" + strconv.Itoa(movieID)
	return r.merge(ctx, path, map[string]any{"monitored": monitored})
}

// Releases asks every indexer what it has for the film, best first. It can take a minute,
// and Prowlarr must be awake.
func (r *Radarr) Releases(ctx context.Context, movieID int) ([]Release, error) {
	var releases []Release
	err := r.api.Get(ctx, "/release?movieId="+strconv.Itoa(movieID), &releases)
	return releases, err
}

// Grab downloads a release that Releases listed and monitors the film. Prowlarr and
// qBittorrent must be awake.
func (r *Radarr) Grab(ctx context.Context, movieID int, release Release) error {
	search := func() ([]Release, error) { return r.Releases(ctx, movieID) }
	if err := r.grab(ctx, movieID, release, search); err != nil {
		return err
	}
	return r.Monitor(ctx, movieID, true)
}

// GrabBest monitors the film and starts a search that downloads the best release.
// Prowlarr and qBittorrent must be awake until Radarr is idle again.
func (r *Radarr) GrabBest(ctx context.Context, movieID int) error {
	if err := r.Monitor(ctx, movieID, true); err != nil {
		return err
	}
	_, err := r.run(ctx, "MoviesSearch", map[string]any{"movieIds": []int{movieID}})
	return err
}

// Missing lists the monitored films without a file that are available by now.
func (r *Radarr) Missing(ctx context.Context) ([]Movie, error) {
	movies, err := all[Movie](ctx, &r.app, "/wanted/missing", url.Values{"monitored": {"true"}})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(movies, func(m Movie) bool { return !m.IsAvailable }), nil
}

// SearchMissing starts a search for every film that Missing lists. Prowlarr and
// qBittorrent must be awake until Radarr is idle again.
func (r *Radarr) SearchMissing(ctx context.Context) error {
	_, err := r.run(ctx, "MissingMoviesSearch", nil)
	return err
}
