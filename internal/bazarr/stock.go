package bazarr

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/activity"
)

const (
	// settleTime is how long to wait for Bazarr to learn what Radarr and Sonarr have.
	settleTime = 6 * time.Second
	// quietTime is how long Check may pause between learning that and its search: it looks every
	// taskPollInterval.
	quietTime = taskPollInterval * 3 / 2
	// lookInterval is short, as somebody waits for the answer.
	lookInterval = taskPollInterval / 4
)

// Stock is the subtitles that a title has.
type Stock struct {
	Videos  int // Zero until Bazarr knows that one is in the library.
	Present []Present
}

// Present counts the videos of a title that have subtitles in a language: in a file next to the
// video or, without one, inside it.
type Present struct {
	Language
	Files, Inside int
}

// In returns what the title has in a language, with zeros if that is nothing.
func (s Stock) In(language Language) Present {
	for _, present := range s.Present {
		if present.code == language.code {
			return present
		}
	}
	return Present{Language: language}
}

// Stock returns the subtitles that a title really has, also in languages that nobody chose if they
// are files. The ID is that of Radarr or Sonarr.
func (b *Bazarr) Stock(ctx context.Context, library Library, titleID int) (Stock, error) {
	var videos struct {
		Data []struct {
			Subtitles []struct {
				Name, Code2 string
				Path        string // Empty for subtitles inside the video.
				Forced      bool
			}
		}
	}
	path := fmt.Sprintf("%s?%s[]=%d", library.videos, library.idField, titleID)
	if err := b.api.Get(ctx, path, &videos); err != nil {
		return Stock{}, err
	}
	stock := Stock{Videos: len(videos.Data)}
	for _, video := range videos.Data {
		inFile := map[Language]bool{}
		for _, subtitle := range video.Subtitles {
			// Forced ones only translate signs and foreign words.
			if subtitle.Code2 == "" || subtitle.Forced {
				continue
			}
			language := byCode(subtitle.Code2)
			if language.Name == subtitle.Code2 {
				language.Name = cmp.Or(subtitle.Name, subtitle.Code2)
			}
			inFile[language] = inFile[language] || subtitle.Path != ""
		}
		for language, file := range inFile {
			stock.count(language, file)
		}
	}
	return stock, nil
}

func (s *Stock) count(language Language, file bool) {
	at := -1
	for i := range s.Present {
		if s.Present[i].code == language.code {
			at = i
		}
	}
	if at < 0 {
		at = len(s.Present)
		s.Present = append(s.Present, Present{Language: language})
	}
	if file {
		s.Present[at].Files++
	} else {
		s.Present[at].Inside++
	}
}

// Searching reports whether Bazarr looks for subtitles now. Before that, it lets Bazarr learn what
// Radarr and Sonarr have, as it does when it wakes and before each search.
func (b *Bazarr) Searching(ctx context.Context) (bool, error) {
	deadline := time.Now().Add(settleTime)
	var active time.Time // When a job was last seen.
	for {
		var jobs struct {
			Data []struct {
				Name   string `json:"job_name"`
				Status jobStatus
			}
		}
		if err := b.api.Get(ctx, "/system/jobs", &jobs); err != nil {
			return false, err
		}
		for _, job := range jobs.Data {
			if job.Status.activity() == activity.Idle {
				continue
			}
			if strings.HasPrefix(job.Name, "Searching") ||
				strings.HasPrefix(job.Name, "Downloading missing subtitles") {
				return true, nil
			}
			active = time.Now()
		}
		if time.Since(active) >= quietTime {
			return false, nil
		}
		if time.Now().After(deadline) {
			return true, nil // A search usually follows, and nobody can tell yet what is missing.
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(lookInterval):
		}
	}
}
