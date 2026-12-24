package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyTheRightDiskIsErased(t *testing.T) {
	const id, otherID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "ZYXWVUTSRQPONMLKJIHGFEDCBA"
	tests := map[string]struct {
		marker  string
		moved   bool // The disk is a copy, so it has the same marker but is another one.
		erasing bool
	}{
		"the right disk":   {marker: id, erasing: true},
		"another disk":     {marker: otherID},
		"a copy of it":     {marker: id, moved: true},
		"no marker at all": {},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir()
			video := filepath.Join(path, "library", "film.mkv")
			if err := os.Mkdir(filepath.Dir(video), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(video, []byte("video"), 0o600); err != nil {
				t.Fatal(err)
			}
			if test.marker != "" {
				err := os.WriteFile(filepath.Join(path, marker), []byte(test.marker), 0o600)
				if err != nil {
					t.Fatal(err)
				}
			}
			expected, err := Location(path)
			if err != nil {
				t.Fatal(err)
			}
			if test.moved {
				expected = "another-uuid:/videos"
			}
			if _, err := FindVideos(path, id, expected); (err == nil) != test.erasing {
				t.Errorf("FindVideos: got %v", err)
			}
			if err := EraseVideos(path, id, expected); (err == nil) != test.erasing {
				t.Errorf("EraseVideos: got %v", err)
			}
			if _, err := os.Stat(video); os.IsNotExist(err) != test.erasing {
				t.Errorf("the video: got %v, want erased %v", err, test.erasing)
			}
		})
	}
}
