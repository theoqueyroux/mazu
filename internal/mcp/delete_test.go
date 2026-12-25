package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
)

// Deleting a film must leave every download that could have the video of another title.
func TestDeleteKeepsDownloadsWithOtherVideos(t *testing.T) {
	const id, other = 1, 2
	tests := map[string]struct {
		category string
		names    []string
		known    []int
		imports  map[string]string // From a file of the download to the folder that has it too.
		deleted  bool
		stays    bool
	}{
		"its own": {
			"radarr", []string{"a.mkv"}, []int{id},
			map[string]string{"a.mkv": "A"}, true, false,
		},
		"with a sample": {"radarr", []string{"a.mkv", "Sample/b.mkv"}, []int{id}, nil, true, false},
		"no history":    {"radarr", []string{"a.mkv"}, nil, map[string]string{"a.mkv": "A"}, true, false},
		"of another": {
			"radarr", []string{"b.mkv"}, []int{other},
			map[string]string{"b.mkv": "B"}, false, false,
		},
		"for two":     {"radarr", []string{"a.mkv"}, []int{id, other}, nil, false, true},
		"a pack":      {"radarr", []string{"a.mkv", "b.mkv"}, []int{id}, nil, false, true},
		"of the user": {"", []string{"a.mkv"}, nil, map[string]string{"a.mkv": "A"}, false, true},
		"file of others": {
			"radarr", []string{"a.srt"}, []int{id},
			map[string]string{"a.srt": "B"}, false, true,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			movies := filepath.Join(root, "library/movies")
			for _, folder := range []string{"library/movies/A", "library/movies/B", "library/series"} {
				if err := os.MkdirAll(filepath.Join(root, folder), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range test.names {
				file := filepath.Join(root, "downloads/radarr", name)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("video"), 0o600); err != nil {
					t.Fatal(err)
				}
				if folder, ok := test.imports[name]; ok {
					if err := os.Link(file, filepath.Join(movies, folder, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			links, err := media.ReadLinks(root)
			if err != nil {
				t.Fatal(err)
			}
			what := removal{title: title{id: id}, folder: filepath.Join(movies, "A")}
			torrent := qbittorrent.Torrent{
				Category: test.category, State: qbittorrent.StalledUploading, Progress: 1,
				SavePath: "/media/downloads/radarr",
			}
			r := remover{media: root}
			if err := r.judge(&what, film, torrent, test.names, test.known, links); err != nil {
				t.Fatal(err)
			}
			if deleted := len(what.downloads) == 1; deleted != test.deleted {
				t.Errorf("deleted: %v, want %v", deleted, test.deleted)
			}
			if stays := len(what.stays) == 1; stays != test.stays {
				t.Errorf("named as kept: %v, want %v", stays, test.stays)
			}
		})
	}
}
