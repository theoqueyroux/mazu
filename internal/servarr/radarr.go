package servarr

import (
	"context"
	"fmt"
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
		files:         "/moviefile",
		refresh:       "RefreshMovie",
		isNew:         "isNewMovie",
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

// Add puts a film in the library without looking for downloads and returns its ID there
// and whether it is new.
func (r *Radarr) Add(ctx context.Context, tmdbID, profileID int) (id int, added bool, err error) {
	options := func(map[string]any) map[string]any {
		return map[string]any{"monitored": false, "minimumAvailability": "released"}
	}
	return r.add(ctx, fmt.Sprintf("tmdb:%d", tmdbID), profileID, options)
}

// FindMovie returns the film of the library with this ID, or ErrNoTitle.
func (r *Radarr) FindMovie(ctx context.Context, tmdbID int) (Movie, error) {
	return findTitle[Movie](ctx, &r.app, "/movie?tmdbId="+strconv.Itoa(tmdbID))
}

// Movies returns every film of the library.
func (r *Radarr) Movies(ctx context.Context) ([]Movie, error) {
	return get[[]Movie](ctx, &r.app, "/movie")
}

// Movie returns a film of the library.
func (r *Radarr) Movie(ctx context.Context, movieID int) (Movie, error) {
	return get[Movie](ctx, &r.app, "/movie/"+strconv.Itoa(movieID))
}

// Releases asks every indexer what it has for the film, best first. It can take a minute,
// and Prowlarr must be awake.
func (r *Radarr) Releases(ctx context.Context, movieID int) ([]Release, error) {
	return get[[]Release](ctx, &r.app, "/release?movieId="+strconv.Itoa(movieID))
}

// Grab downloads a release that Releases listed. Whether Radarr looks for others stays the
// caller's choice. Prowlarr and qBittorrent must be awake.
func (r *Radarr) Grab(ctx context.Context, movieID int, release Release) error {
	search := func() ([]Release, error) { return r.Releases(ctx, movieID) }
	return r.grab(ctx, movieID, release, search)
}

// SearchMissing starts a search for every monitored film without a file. Prowlarr and
// qBittorrent must be awake until Radarr is idle again.
func (r *Radarr) SearchMissing(ctx context.Context) error {
	_, err := r.run(ctx, "MissingMoviesSearch", nil)
	return err
}
