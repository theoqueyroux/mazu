package mcp

import (
	"context"
	"fmt"
	"slices"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

type kind string

const (
	film   kind = "film"
	series kind = "series"
)

// target is what the user wants. A film has season 0.
type target struct {
	kind       kind
	id, season int
}

// title is a target in the library of Radarr or Sonarr.
type title struct {
	id, season int
	name       servarr.Untrusted
	year       int
	added      bool // It was not in the library before.
}

// offer is a release and the episodes it brings. A film is its own episode 0.
type offer struct {
	servarr.Release
	episodes []int
}

// catalog is what the tools need from Radarr for films and from Sonarr for series.
type catalog interface {
	service() string
	// find returns up to maxMatches titles.
	find(ctx context.Context, text string) ([]match, error)
	// open adds the title to the library unless it is there.
	open(ctx context.Context, wanted target) (title, error)
	// offers lists what the indexers have for this title and no other, best first.
	offers(ctx context.Context, wanted title) ([]offer, error)
	// taken says for each episode why no release may bring it.
	taken(ctx context.Context, wanted title) (map[int]string, error)
	// needed reports whether anything of the title is there or on its way, in any season.
	needed(ctx context.Context, titleID int) (bool, error)
	grab(ctx context.Context, wanted title, chosen offer) error

	// AcceptAnyQuality lets a search rate all of them, until restore is called.
	AcceptAnyQuality(ctx context.Context, titleID int) (restore func() error, err error)
	// Forget takes a title out of the library and deletes no file.
	Forget(ctx context.Context, titleID int) error
	SetTag(ctx context.Context, titleID int, prefix, label string) error
	Indexers(ctx context.Context) (int, error)
	Queue(ctx context.Context) ([]servarr.QueueItem, error)
	FreshQueue(ctx context.Context) ([]servarr.QueueItem, error)
	Imported(ctx context.Context) (map[string]bool, error)
}

const (
	inLibrary   = "is already in the library"
	downloading = "is already being downloaded"
)

type films struct{ *servarr.Radarr }

func (films) service() string { return "radarr" }

func (f films) find(ctx context.Context, text string) ([]match, error) {
	movies, err := f.Lookup(ctx, text)
	if err != nil {
		return nil, err
	}
	matches := make([]match, min(len(movies), maxMatches))
	for i := range matches {
		movie := movies[i]
		matches[i] = match{
			Kind: film, ID: movie.TMDBID, Year: movie.Year, Library: isAbsent,
			Title: movie.Title, Overview: shorten(movie.Overview),
		}
		if movie.ID > 0 {
			if matches[i].Library, err = f.presence(ctx, movie.ID); err != nil {
				return nil, err
			}
		}
	}
	return matches, nil
}

// presence asks for the film itself, as a lookup does not tell whether it has a file.
func (f films) presence(ctx context.Context, movieID int) (presence, error) {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := f.Queue(ctx)
	if err != nil {
		return "", err
	}
	movie, err := f.Movie(ctx, movieID)
	switch {
	case err != nil:
		return "", err
	case movie.HasFile:
		return isPresent, nil
	case slices.ContainsFunc(queue, func(q servarr.QueueItem) bool { return q.MovieID == movieID }):
		return isComing, nil
	default:
		return isAdded, nil
	}
}

func (f films) open(ctx context.Context, wanted target) (title, error) {
	profile, err := f.NewTitleProfile(ctx)
	if err != nil {
		return title{}, err
	}
	id, added, err := f.Add(ctx, wanted.id, profile)
	if err != nil {
		return title{id: id, added: added}, err
	}
	movie, err := f.Movie(ctx, id)
	return title{id: id, name: movie.Title, year: movie.Year, added: added}, err
}

func (f films) offers(ctx context.Context, wanted title) ([]offer, error) {
	releases, err := f.Releases(ctx, wanted.id)
	var offers []offer
	for _, release := range releases {
		if release.MovieID == wanted.id {
			offers = append(offers, offer{release, []int{0}})
		}
	}
	return offers, err
}

func (f films) taken(ctx context.Context, wanted title) (map[int]string, error) {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := f.FreshQueue(ctx)
	if err != nil {
		return nil, err
	}
	movie, err := f.Movie(ctx, wanted.id)
	if err != nil {
		return nil, err
	}
	if movie.HasFile {
		return map[int]string{0: inLibrary}, nil
	}
	for _, item := range queue {
		if item.MovieID == wanted.id {
			return map[int]string{0: downloading}, nil
		}
	}
	return nil, nil
}

func (f films) needed(ctx context.Context, titleID int) (bool, error) {
	taken, err := f.taken(ctx, title{id: titleID})
	return len(taken) > 0, err
}

func (f films) grab(ctx context.Context, wanted title, chosen offer) error {
	return f.Grab(ctx, wanted.id, chosen.Release)
}

type shows struct{ *servarr.Sonarr }

func (shows) service() string { return "sonarr" }

func (s shows) find(ctx context.Context, text string) ([]match, error) {
	found, err := s.Lookup(ctx, text)
	if err != nil {
		return nil, err
	}
	matches := make([]match, min(len(found), maxMatches))
	for i := range matches {
		show := found[i]
		matches[i] = match{
			Kind: series, ID: show.TVDBID, Year: show.Year, Library: isAbsent,
			Seasons: seasonNumbers(show), Title: show.Title, Overview: shorten(show.Overview),
		}
		if show.ID > 0 {
			matches[i].Library, matches[i].Present, err = s.presence(ctx, show.ID)
			if err != nil {
				return nil, err
			}
		}
	}
	return matches, nil
}

// presence asks for the series itself, as a lookup does not count its files.
func (s shows) presence(ctx context.Context, seriesID int) (presence, []season, error) {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := s.Queue(ctx)
	if err != nil {
		return "", nil, err
	}
	show, err := s.Series(ctx, seriesID)
	if err != nil {
		return "", nil, err
	}
	overall, seasons := isAdded, []season{}
	for _, known := range show.Seasons {
		coming := slices.ContainsFunc(queue, func(q servarr.QueueItem) bool {
			return q.SeriesID == seriesID && q.SeasonNumber == known.Number
		})
		files := known.Statistics.Files
		if files == 0 && !coming {
			continue
		}
		seasons = append(seasons, season{known.Number, files, known.Statistics.Episodes, coming})
		if files > 0 {
			overall = isPresent
		} else if overall == isAdded {
			overall = isComing
		}
	}
	return overall, seasons, nil
}

func seasonNumbers(show servarr.Series) []int {
	numbers := make([]int, len(show.Seasons))
	for i, season := range show.Seasons {
		numbers[i] = season.Number
	}
	return numbers
}

func (s shows) open(ctx context.Context, wanted target) (title, error) {
	profile, err := s.NewTitleProfile(ctx)
	if err != nil {
		return title{}, err
	}
	id, added, err := s.Add(ctx, wanted.id, profile)
	if err != nil {
		return title{}, err
	}
	show, err := s.Series(ctx, id)
	if err != nil {
		return title{}, err
	}
	if numbers := seasonNumbers(show); !slices.Contains(numbers, wanted.season) {
		return title{}, problem(fmt.Sprintf("there is no season %d; the seasons are %v",
			wanted.season, numbers))
	}
	return title{
		id: id, season: wanted.season, name: show.Title, year: show.Year, added: added,
	}, nil
}

func (s shows) offers(ctx context.Context, wanted title) ([]offer, error) {
	episodes, err := s.Episodes(ctx, wanted.id, wanted.season)
	if err != nil {
		return nil, err
	}
	known := make(map[int]bool, len(episodes))
	for _, episode := range episodes {
		known[episode.Number] = true
	}
	releases, err := s.Releases(ctx, wanted.id, wanted.season)
	var offers []offer
	for _, release := range releases {
		// Nothing can tell whether an episode that Sonarr does not know is there already.
		unknown := slices.ContainsFunc(release.Episodes, func(n int) bool { return !known[n] })
		if matchesSeason(release, wanted) && !unknown {
			offers = append(offers, offer{release, release.Episodes})
		}
	}
	return offers, err
}

func matchesSeason(release servarr.Release, wanted title) bool {
	return release.SeriesID == wanted.id && release.SeasonNumber == wanted.season &&
		len(release.SeasonNumbers) <= 1 && len(release.Episodes) > 0
}

func (s shows) taken(ctx context.Context, wanted title) (map[int]string, error) {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := s.FreshQueue(ctx)
	if err != nil {
		return nil, err
	}
	episodes, err := s.Episodes(ctx, wanted.id, wanted.season)
	if err != nil {
		return nil, err
	}
	queued := make(map[int]bool, len(queue))
	for _, item := range queue {
		queued[item.EpisodeID] = true
	}
	taken := map[int]string{}
	for _, episode := range episodes {
		if queued[episode.ID] {
			taken[episode.Number] = downloading
		}
		if episode.HasFile {
			taken[episode.Number] = inLibrary
		}
	}
	return taken, nil
}

func (s shows) needed(ctx context.Context, titleID int) (bool, error) {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := s.FreshQueue(ctx)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(queue, func(item servarr.QueueItem) bool {
		return item.SeriesID == titleID
	}) {
		return true, nil
	}
	show, err := s.Series(ctx, titleID)
	if err != nil {
		return false, err
	}
	for _, season := range seasonNumbers(show) {
		episodes, err := s.Episodes(ctx, titleID, season)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(episodes, func(e servarr.Episode) bool { return e.HasFile }) {
			return true, nil
		}
	}
	return false, nil
}

func (s shows) grab(ctx context.Context, wanted title, chosen offer) error {
	return s.Grab(ctx, wanted.id, wanted.season, chosen.Release)
}
