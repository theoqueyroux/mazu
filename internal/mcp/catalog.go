package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/bazarr"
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
	episodes   string // Such as "3, 4", or empty for a film or a whole season.
}

func joinEpisodes(numbers []int) string {
	numbers = slices.Compact(slices.Sorted(slices.Values(numbers)))
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(numbers), " ", ", "), "[]")
}

// part names what is wanted of a series.
func part(season int, episodes []int) string {
	name := fmt.Sprintf("season %d", season)
	switch len(episodes) {
	case 0:
		return name
	case 1:
		return name + ", episode " + joinEpisodes(episodes)
	default:
		return name + ", episodes " + joinEpisodes(episodes)
	}
}

// title is a target in the library of Radarr or Sonarr.
type title struct {
	id, season int
	episodes   []int // Empty for the whole season.
	name       servarr.Untrusted
	year       int
	added      bool // It was not in the library before.
	original   servarr.Language
}

// offer is a release and the episodes it brings. A film is its own episode 0.
type offer struct {
	servarr.Release
	episodes []int
	// dub is a film without its original language, while other offers have it. Only a user who names
	// its audio gets it.
	dub     bool
	recount *recount
}

// catalog is what the tools need from Radarr for films and from Sonarr for series.
type catalog interface {
	service() string
	// subtitles is where Bazarr has these titles.
	subtitles() bazarr.Library
	// find returns up to maxMatches titles.
	find(ctx context.Context, text string) ([]match, error)
	// all returns every title of the library, with or without video.
	all(ctx context.Context) ([]match, error)
	// known returns a title of the library by the ID that search gives, or servarr.ErrNoTitle.
	known(ctx context.Context, id int) (title, error)
	// open adds the title to the library unless it is there.
	open(ctx context.Context, wanted target) (title, error)
	// offers lists what the indexers have for this title and no other, best first.
	// It does not ask them for a season that is taken as a whole.
	offers(ctx context.Context, wanted title, taken map[int]string) ([]offer, error)
	// taken says for each episode why no release may bring it.
	taken(ctx context.Context, wanted title) (map[int]string, error)
	// needed reports whether anything of the title is there or on its way, in any season.
	needed(ctx context.Context, titleID int) (bool, error)
	grab(ctx context.Context, wanted title, chosen offer) error

	// AcceptAnyQuality lets a search rate all of them, until restore is called.
	AcceptAnyQuality(ctx context.Context, titleID int) (restore func() error, err error)
	// Quality is what a title keeps to, or nothing if mazu did not set it.
	Quality(ctx context.Context, titleID int) (servarr.Choice, error)
	SetQuality(ctx context.Context, titleID int, wanted servarr.Choice) error
	// Forget takes a title out of the library and deletes no file.
	Forget(ctx context.Context, titleID int) error
	// Tag returns the tag that starts with prefix, or nothing.
	Tag(ctx context.Context, titleID int, prefix string) (string, error)
	SetTag(ctx context.Context, titleID int, prefix, label string) error
	Indexers(ctx context.Context) (int, error)
	ExpectOriginal(ctx context.Context) error
	Queue(ctx context.Context) ([]servarr.QueueItem, error)
	FreshQueue(ctx context.Context) ([]servarr.QueueItem, error)
	Imported(ctx context.Context) (map[string]int, error)

	// The rest is for Delete, which only a user in the terminal reaches, never for a tool.
	Folder(ctx context.Context, titleID int) (string, error)
	Downloads(ctx context.Context) (map[string][]int, error)
	Ignore(ctx context.Context, titleID int) error
	DeleteVideos(ctx context.Context, titleID int) error
	Delete(ctx context.Context, titleID int) error
}

const (
	inLibrary   = "already in the library"
	downloading = "already being downloaded, as `mazu ls` shows"
)

type films struct{ *servarr.Radarr }

func (films) service() string { return "radarr" }

func (films) subtitles() bazarr.Library { return bazarr.Films }

func (f films) all(ctx context.Context) ([]match, error) {
	movies, err := f.Movies(ctx)
	matches := make([]match, len(movies))
	for i, movie := range movies {
		matches[i] = match{Kind: film, ID: movie.TMDBID, Year: movie.Year, Title: movie.Title}
	}
	return matches, err
}

func (f films) known(ctx context.Context, id int) (title, error) {
	movie, err := f.FindMovie(ctx, id)
	return title{id: movie.ID, name: movie.Title, year: movie.Year}, err
}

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
	return title{
		id: id, name: movie.Title, year: movie.Year, added: added, original: movie.OriginalLanguage,
	}, err
}

func (f films) offers(
	ctx context.Context, wanted title, _ map[int]string,
) ([]offer, error) {
	releases, err := f.Releases(ctx, wanted.id)
	var offers []offer
	for _, release := range releases {
		if release.MovieID == wanted.id {
			offers = append(offers, offer{Release: release, episodes: []int{0}, recount: &recount{}})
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

func (shows) subtitles() bazarr.Library { return bazarr.Shows }

func (s shows) all(ctx context.Context) ([]match, error) {
	shows, err := s.AllSeries(ctx)
	matches := make([]match, len(shows))
	for i, show := range shows {
		matches[i] = match{Kind: series, ID: show.TVDBID, Year: show.Year, Title: show.Title}
	}
	return matches, err
}

func (s shows) known(ctx context.Context, id int) (title, error) {
	show, err := s.FindSeries(ctx, id)
	return title{id: show.ID, name: show.Title, year: show.Year}, err
}

func (s shows) find(ctx context.Context, text string) ([]match, error) {
	found, err := s.Lookup(ctx, text)
	if err != nil {
		return nil, err
	}
	matches := make([]match, min(len(found), maxMatches))
	for i := range matches {
		if matches[i], err = s.describe(ctx, found[i]); err != nil {
			return nil, err
		}
	}
	return matches, nil
}

// owned returns the series of the library with this title and year.
func (s shows) owned(ctx context.Context, title string, year int) ([]match, error) {
	all, err := s.AllSeries(ctx)
	var matches []match
	for _, show := range all {
		if show.Year != year || !strings.EqualFold(string(show.Title), title) {
			continue
		}
		found, err := s.describe(ctx, show)
		if err != nil {
			return nil, err
		}
		matches = append(matches, found)
	}
	return matches, err
}

func (s shows) describe(ctx context.Context, show servarr.Series) (match, error) {
	found := match{
		Kind: series, ID: show.TVDBID, Year: show.Year, Library: isAbsent,
		Seasons: seasonNumbers(show), Title: show.Title, Overview: shorten(show.Overview),
	}
	if show.ID > 0 {
		if err := s.addPresence(ctx, show.ID, &found); err != nil {
			return match{}, err
		}
	}
	return found, nil
}

// addPresence asks for the series itself, as a lookup does not count its files.
func (s shows) addPresence(ctx context.Context, seriesID int, to *match) error {
	// The queue is read first: a download that leaves it meanwhile shows up as a file.
	queue, err := s.Queue(ctx)
	if err != nil {
		return err
	}
	show, err := s.Series(ctx, seriesID)
	if err != nil {
		return err
	}
	to.Library, to.Followed = isAdded, show.Followed()
	if to.kept, err = s.Quality(ctx, seriesID); err != nil {
		return err
	}
	for _, known := range show.Seasons {
		coming := slices.ContainsFunc(queue, func(q servarr.QueueItem) bool {
			return q.SeriesID == seriesID && q.SeasonNumber == known.Number
		})
		files := known.Statistics.Files
		if files == 0 && !coming {
			continue
		}
		to.Present = append(to.Present, season{known.Number, files, known.Statistics.Episodes, coming})
		if files > 0 {
			to.Library = isPresent
		} else if to.Library == isAdded {
			to.Library = isComing
		}
	}
	return nil
}

func seasonNumbers(show servarr.Series) []int {
	numbers := make([]int, len(show.Seasons))
	for i, season := range show.Seasons {
		numbers[i] = season.Number
	}
	return numbers
}

// open checks the season and the episodes only once the title is there, as no lookup lists them.
func (s shows) open(ctx context.Context, wanted target) (title, error) {
	show, opened, err := s.add(ctx, wanted)
	if err != nil {
		return opened, err
	}
	if numbers := seasonNumbers(show); !slices.Contains(numbers, wanted.season) {
		return opened, problem(fmt.Sprintf("there is no season %d; the seasons are %v",
			wanted.season, numbers))
	}
	if wanted.episodes == "" {
		return opened, nil
	}
	episodes, err := s.Episodes(ctx, opened.id, wanted.season)
	if err != nil {
		return opened, err
	}
	for text := range strings.SplitSeq(wanted.episodes, ", ") {
		number, _ := strconv.Atoi(text) // It was made of numbers.
		if !slices.ContainsFunc(episodes, func(e servarr.Episode) bool { return e.Number == number }) {
			return opened, problem(fmt.Sprintf("season %d has no episode %d; it has %d episodes",
				wanted.season, number, len(episodes)))
		}
		opened.episodes = append(opened.episodes, number)
	}
	return opened, nil
}

// add returns the series as the library has it, and adds it first if it has to.
func (s shows) add(ctx context.Context, wanted target) (servarr.Series, title, error) {
	profile, err := s.NewTitleProfile(ctx)
	if err != nil {
		return servarr.Series{}, title{}, err
	}
	id, added, err := s.Add(ctx, wanted.id, profile)
	opened := title{id: id, season: wanted.season, added: added}
	if err != nil {
		return servarr.Series{}, opened, err
	}
	show, err := s.Series(ctx, id)
	if err == nil {
		err = s.MarkAnime(ctx, &show)
	}
	opened.name, opened.year = show.Title, show.Year
	opened.original = show.OriginalLanguage
	return show, opened, err
}

func (s shows) offers(
	ctx context.Context, wanted title, taken map[int]string,
) ([]offer, error) {
	episodes, err := s.wanted(ctx, wanted)
	if err != nil {
		return nil, err
	}
	// A search takes long, and could only bring what is there.
	if len(episodes) > 0 && !slices.ContainsFunc(episodes, func(e servarr.Episode) bool {
		return taken[e.Number] == ""
	}) {
		return nil, seasonTaken(wanted.season, taken)
	}
	if err := checkAired(episodes); err != nil {
		return nil, err
	}
	releases, err := s.releases(ctx, wanted, episodes)
	var offers []offer
	for _, release := range releases {
		// Nothing can tell whether an episode that Sonarr does not know is there already.
		other := slices.ContainsFunc(release.Episodes, func(number int) bool {
			return !slices.ContainsFunc(episodes, func(e servarr.Episode) bool {
				return e.Number == number
			})
		})
		if matchesSeason(release, wanted) && !other {
			offers = append(offers, offer{
				Release: release, episodes: release.Episodes, recount: &recount{},
			})
		}
	}
	return offers, err
}

// wanted lists the episodes that the user wants.
func (s shows) wanted(ctx context.Context, wanted title) ([]servarr.Episode, error) {
	episodes, err := s.Episodes(ctx, wanted.id, wanted.season)
	return slices.DeleteFunc(episodes, func(e servarr.Episode) bool {
		return len(wanted.episodes) > 0 && !slices.Contains(wanted.episodes, e.Number)
	}), err
}

// releases asks for one episode by its number: an indexer may cut the answer for a whole season.
func (s shows) releases(
	ctx context.Context, wanted title, episodes []servarr.Episode,
) ([]servarr.Release, error) {
	if len(wanted.episodes) == 1 && len(episodes) == 1 {
		return s.EpisodeReleases(ctx, episodes[0].ID)
	}
	show, err := s.Series(ctx, wanted.id)
	if err != nil {
		return nil, err
	}
	if !show.IsAnime() || len(episodes) == 0 {
		return s.Releases(ctx, wanted.id, wanted.season)
	}
	return s.animeReleases(ctx, wanted, episodes)
}

// animeReleases also asks for an episode. For a season, Sonarr only looks for names with "S01", and
// many of anime have "01-26" instead, which it finds with the number of any episode.
func (s shows) animeReleases(
	ctx context.Context, wanted title, episodes []servarr.Episode,
) ([]servarr.Release, error) {
	if wanted.season == 0 { // Sonarr looks for no specials of anime as a season.
		var found []servarr.Release
		for _, episode := range episodes {
			releases, err := s.EpisodeReleases(ctx, episode.ID)
			if err != nil {
				return nil, err
			}
			found = append(found, releases...)
		}
		return servarr.MergeReleases(found), nil
	}
	var numbered []servarr.Release
	var numberedErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		numbered, numberedErr = s.EpisodeReleases(ctx, episodes[0].ID)
	}()
	named, err := s.Releases(ctx, wanted.id, wanted.season)
	<-done
	if err := errors.Join(err, numberedErr); err != nil {
		return nil, err
	}
	return servarr.MergeReleases(named, numbered), nil
}

// earlyRelease is how long before its hour an episode may appear somewhere.
const earlyRelease = 24 * time.Hour

// checkAired refuses a search that can only find fakes.
func checkAired(episodes []servarr.Episode) error {
	var first time.Time
	for _, episode := range episodes {
		if episode.Airs.IsZero() || time.Until(episode.Airs) < earlyRelease {
			return nil
		}
		if first.IsZero() || episode.Airs.Before(first) {
			first = episode.Airs
		}
	}
	if first.IsZero() {
		return nil
	}
	return problem("this has not aired yet; it starts on " + first.Local().Format(time.DateOnly) +
		". To get it as soon as it is out, monitor the series in Sonarr or use the tool follow")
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
	if err != nil || show.Monitored {
		return show.Monitored, err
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
	return s.Grab(ctx, wanted.id, chosen.Release, func() ([]servarr.Release, error) {
		episodes, err := s.wanted(ctx, wanted)
		if err != nil {
			return nil, err
		}
		return s.releases(ctx, wanted, episodes)
	})
}
