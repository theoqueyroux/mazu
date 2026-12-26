package bazarr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/activity"
)

// ErrNotDownloaded says that Bazarr could not get a subtitle that it found.
var ErrNotDownloaded = errors.New("the subtitle was not downloaded")

// Video is a film or an episode that Bazarr knows, with its subtitles in one language.
type Video struct {
	ID, Season, Episode int
	Files               []File
	Inside              bool // The video itself has some too.
}

// File is a subtitle next to a video, with its path in the container.
type File struct {
	Path string
	HI   bool // For the hearing impaired.
}

// Videos returns the videos of a title. The ID is that of Radarr or Sonarr.
func (b *Bazarr) Videos(
	ctx context.Context, library Library, titleID int, language Language,
) ([]Video, error) {
	var known struct {
		Data []struct {
			Season, Episode int
			RadarrID        int `json:"radarrId"`
			SonarrEpisodeID int `json:"sonarrEpisodeId"`
			Subtitles       []struct {
				Code2, Path string
				Forced, HI  bool
			}
		}
	}
	path := fmt.Sprintf("%s?%s[]=%d", library.videos, library.idField, titleID)
	if err := b.api.Get(ctx, path, &known); err != nil {
		return nil, err
	}
	videos := make([]Video, len(known.Data))
	for i, data := range known.Data {
		video := Video{
			ID: data.RadarrID + data.SonarrEpisodeID, Season: data.Season, Episode: data.Episode,
		}
		for _, subtitle := range data.Subtitles {
			switch {
			case subtitle.Code2 != language.code || subtitle.Forced:
			case subtitle.Path == "":
				video.Inside = true
			default:
				video.Files = append(video.Files, File{subtitle.Path, subtitle.HI})
			}
		}
		videos[i] = video
	}
	return videos, nil
}

// Found is a subtitle that a site offers. Its texts come from strangers.
type Found struct {
	Provider  string
	URL       string
	Releases  []string `json:"release_info"`
	Score     int      // How well it fits the video, in percent.
	HI        string   `json:"hearing_impaired"` // "True" or "False", as the rest.
	Forced    string
	Language  string
	Original  string `json:"original_format"`
	Reference string `json:"subtitle"` // Bazarr forgets it after an hour.
}

// Find asks every site for subtitles of a video, best first. Bazarr only looks for languages that
// the title should have, and leaves out what is blocked.
func (b *Bazarr) Find(
	ctx context.Context, library Library, videoID int, language Language,
) ([]Found, error) {
	var answer struct{ Data []Found }
	path := fmt.Sprintf("/providers%s?%s=%d", library.videos, library.videoField, videoID)
	if err := b.api.Get(ctx, path, &answer); err != nil {
		return nil, err
	}
	code := language.code
	if code == "pb" {
		code = "pt-BR" // Only here, Bazarr does not use its own code.
	}
	var found []Found
	for _, subtitle := range answer.Data {
		if subtitle.Language == code && subtitle.Forced != "True" {
			found = append(found, subtitle)
		}
	}
	return found, nil
}

// Pause is a site that Bazarr does not ask for a while, because of an error there. Until is such as
// "in 10 minutes".
type Pause struct{ Site, Until string }

// Pauses returns the sites that Find leaves out now.
func (b *Bazarr) Pauses(ctx context.Context) ([]Pause, error) {
	var sites struct {
		Data []struct{ Name, Retry string }
	}
	if err := b.api.Get(ctx, "/providers", &sites); err != nil {
		return nil, err
	}
	var pauses []Pause
	for _, site := range sites.Data {
		if site.Retry != "-" {
			pauses = append(pauses, Pause{site.Name, site.Retry})
		}
	}
	return pauses, nil
}

// Origin tells which subtitle of a site a file is. It is empty if Bazarr did not download it.
type Origin struct{ Provider, ID string }

// Is reports whether found is that subtitle, as far as its address tells.
func (o Origin) Is(found Found) bool {
	return o.ID != "" && o.Provider == found.Provider &&
		(found.URL == o.ID || strings.HasSuffix(found.URL, "/"+o.ID))
}

// Origins returns where the subtitle files of a video came from, by their path.
func (b *Bazarr) Origins(
	ctx context.Context, library Library, videoID int,
) (map[string]Origin, error) {
	var history struct {
		Data []struct {
			Action   int
			Provider string
			ID       string `json:"subs_id"`
			Path     string `json:"subtitles_path"`
		}
	}
	path := fmt.Sprintf("%s/history?%s=%d", library.videos, library.videoField, videoID)
	if err := b.api.Get(ctx, path, &history); err != nil {
		return nil, err
	}
	origins := map[string]Origin{}
	for _, event := range history.Data { // The newest is first.
		if _, ok := origins[event.Path]; ok {
			continue
		}
		origins[event.Path] = Origin{}
		switch event.Action {
		case 1, 2, 3: // Downloaded, picked by hand or upgraded.
			origins[event.Path] = Origin{event.Provider, event.ID}
		}
	}
	return origins, nil
}

// Download saves a found subtitle next to the video, over one with the same name, and returns once
// it is there.
func (b *Bazarr) Download(
	ctx context.Context, library Library, titleID, videoID int, found Found,
) error {
	jobs, err := b.jobs(ctx)
	if err != nil {
		return err
	}
	last := 0
	for _, job := range jobs {
		last = max(last, job.ID)
	}
	err = b.change(ctx, http.MethodPost, "/providers"+library.videos, library, titleID, videoID,
		url.Values{
			"hi": {found.HI}, "forced": {found.Forced}, "original_format": {found.Original},
			"provider": {found.Provider}, "subtitle": {found.Reference},
		})
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lookInterval):
		}
		// The answer names no job, so it is the first one of this kind since then.
		if jobs, err = b.jobs(ctx); err != nil {
			return err
		}
		for _, job := range jobs {
			if job.ID <= last || !strings.HasPrefix(job.Name, "Manually download") &&
				!strings.HasPrefix(job.Name, "Failed to manually download") {
				continue
			}
			if job.Status.activity() != activity.Idle {
				break
			}
			if job.Status == "completed" && strings.HasPrefix(job.Name, "Manually downloaded") {
				return nil
			}
			return ErrNotDownloaded
		}
	}
}

type job struct {
	ID     int    `json:"job_id"`
	Name   string `json:"job_name"`
	Status jobStatus
}

func (b *Bazarr) jobs(ctx context.Context) ([]job, error) {
	var jobs struct{ Data []job }
	err := b.api.Get(ctx, "/system/jobs", &jobs)
	return jobs.Data, err
}

// Block deletes the file at path and never downloads origin again. Bazarr has no way to do only
// the second, and does not check that they belong together.
func (b *Bazarr) Block(
	ctx context.Context, library Library, titleID, videoID int, language Language, path string,
	origin Origin,
) error {
	return b.change(ctx, http.MethodPost, library.videos+"/blacklist", library, titleID, videoID,
		url.Values{
			"provider": {origin.Provider}, "subs_id": {origin.ID}, "language": {language.code},
			"subtitles_path": {path},
		})
}

// Delete deletes a subtitle file.
func (b *Bazarr) Delete(
	ctx context.Context, library Library, titleID, videoID int, language Language, file File,
) error {
	return b.change(ctx, http.MethodDelete, library.videos+"/subtitles", library, titleID, videoID,
		url.Values{
			"language": {language.code}, "forced": {"false"}, "hi": {strconv.FormatBool(file.HI)},
			"path": {file.Path},
		})
}

func (b *Bazarr) change(
	ctx context.Context, method, path string, library Library, titleID, videoID int,
	values url.Values,
) error {
	values.Set(library.idField, strconv.Itoa(titleID))
	values.Set(library.videoField, strconv.Itoa(videoID)) // The same as the title for a film.
	return b.api.Do(ctx, method, path+"?"+values.Encode(), nil, nil)
}
