package media

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Whether an import is done decides which services wake, and what the user is told.
func TestReadTellsWhatIsNotImported(t *testing.T) {
	path := t.TempDir()
	add := func(name string) string {
		file := filepath.Join(path, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("video"), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	film := add("library/movies/Film (1950)/film.mkv")
	add("library/movies/Gone (1951)/poster.jpg")
	add("library/movies/.mazu")
	add("library/series/Show/Specials/0.mkv")
	add("library/series/Show/Season 2/1.mkv")
	add("downloads/radarr/Film/Sample/sample.mkv")
	add("downloads/radarr/Film/film.nfo")
	if err := os.Link(film, filepath.Join(path, "downloads/radarr/Film/film.mkv")); err != nil {
		t.Fatal(err)
	}
	add("downloads/sonarr/Show.S03/1.mkv")

	contents, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(contents.Films) != 1 || contents.Films[0].Name != "Film (1950)" {
		t.Errorf("got films %v", contents.Films)
	}
	if len(contents.Series) != 1 || !slices.Equal(contents.Series[0].Seasons, []int{0, 2}) {
		t.Errorf("got series %v", contents.Series)
	}
	if contents.Unfinished || contents.Waiting["radarr"] || !contents.Waiting["sonarr"] {
		t.Errorf("got unfinished %v, waiting %v", contents.Unfinished, contents.Waiting)
	}
	add("downloads/incomplete/Other/1.mkv")
	if contents, err = Read(path); err != nil || !contents.Unfinished {
		t.Errorf("missed the unfinished download: %v", err)
	}
}
