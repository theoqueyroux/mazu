package media

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Contents is what the media folder has, as its files tell: no service has to be awake for it.
type Contents struct {
	Films, Series []Title
	// Unfinished tells whether a download is there that is not complete.
	Unfinished bool
	// Waiting has the services, by name, with a complete download that is not in the library.
	Waiting map[string]bool
}

// Title is the folder of a film or series that has videos. Its name can come from strangers.
type Title struct {
	Name    string
	Videos  int
	Bytes   int64
	Seasons []int // In order; 0 has the specials.
}

var (
	videoExtensions = []string{
		".avi", ".divx", ".flv", ".iso", ".m2ts", ".m4v", ".mkv", ".mov", ".mp4", ".mpeg", ".mpg",
		".ogm", ".ts", ".vob", ".webm", ".wmv",
	}
	seasonFolder = regexp.MustCompile(`(?i)^season (\d+)$`)
)

// Read looks at every file below path, the folder that Prepare made.
func Read(path string) (Contents, error) {
	var contents Contents
	var err error
	if contents.Films, err = readTitles(filepath.Join(path, "library/movies")); err != nil {
		return Contents{}, err
	}
	if contents.Series, err = readTitles(filepath.Join(path, "library/series")); err != nil {
		return Contents{}, err
	}
	incomplete := filepath.Join(path, "downloads/incomplete")
	if err := eachFile(incomplete, func(string, fs.FileInfo) {
		contents.Unfinished = true
	}); err != nil {
		return Contents{}, err
	}
	contents.Waiting, err = Waiting(path)
	return contents, err
}

// Waiting returns the services, by name, with a complete download that is not in the library, for
// the folder that Prepare made.
func Waiting(path string) (map[string]bool, error) {
	waiting := map[string]bool{}
	for _, service := range []string{"radarr", "sonarr"} {
		waits, err := hasUnimported(filepath.Join(path, "downloads", service))
		if err != nil {
			return nil, err
		}
		waiting[service] = waits
	}
	return waiting, nil
}

func readTitles(directory string) ([]Title, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	var titles []Title
	for _, entry := range entries {
		title := Title{Name: entry.Name()}
		if err := eachFile(filepath.Join(directory, entry.Name()), title.add); err != nil {
			return nil, err
		}
		if title.Videos == 0 {
			continue
		}
		slices.Sort(title.Seasons)
		title.Seasons = slices.Compact(title.Seasons)
		titles = append(titles, title)
	}
	slices.SortFunc(titles, func(a, b Title) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return titles, nil
}

func (t *Title) add(path string, info fs.FileInfo) {
	if !isVideo(path) {
		return
	}
	t.Videos++
	t.Bytes += info.Size()
	folder := filepath.Base(filepath.Dir(path))
	if strings.EqualFold(folder, "Specials") {
		t.Seasons = append(t.Seasons, 0)
	} else if parts := seasonFolder.FindStringSubmatch(folder); parts != nil {
		number, _ := strconv.Atoi(parts[1]) // It is made of digits.
		t.Seasons = append(t.Seasons, number)
	}
}

// hasUnimported looks for a download without a second name in the library, which an import gives
// to its videos. Samples never get one.
func hasUnimported(directory string) (bool, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		files, linked, left := 0, false, false
		err := eachFile(filepath.Join(directory, entry.Name()), func(path string, info fs.FileInfo) {
			files++
			if info.Sys().(*syscall.Stat_t).Nlink > 1 {
				linked = true
			} else if isVideo(path) && !strings.Contains(strings.ToLower(path), "sample") {
				left = true
			}
		})
		if err != nil {
			return false, err
		}
		if files > 0 && (left || !linked) {
			return true, nil
		}
	}
	return false, nil
}

func isVideo(path string) bool {
	return slices.Contains(videoExtensions, strings.ToLower(filepath.Ext(path)))
}

// eachFile calls use for the files at path or below, without hidden ones. It follows no link, and
// what is moved or deleted meanwhile is no error.
func eachFile(path string, use func(path string, info fs.FileInfo)) error {
	return filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			use(path, info)
		}
		return err
	})
}
