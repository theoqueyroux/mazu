package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/theoqueyroux/mazu/internal/bazarr"
)

// A bad subtitle is better than none, and Bazarr deletes the old one before it writes the new one.
func TestReplaceKeepsTheOldSubtitleUntilTheNewOneIsThere(t *testing.T) {
	const old, second = "library/movies/A/a.en.srt", "library/movies/A/a.en.custom.srt"
	for name, fails := range map[string]bool{"downloaded": false, "failed half way": true} {
		t.Run(name, func(t *testing.T) {
			media := t.TempDir()
			file := filepath.Join(media, old)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			jobs, blocked := "", ""
			service := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					switch r.Method + r.URL.Path {
					case "GET/api/system/jobs":
						io.WriteString(w, `{"data":[`+jobs+`]}`)
					case "POST/api/providers/movies":
						os.Remove(file)
						jobs = `{"job_id":1,"status":"failed","job_name":"Failed to manually download"}`
						if !fails {
							os.WriteFile(file, []byte("new"), 0o644)
							jobs = `{"job_id":1,"status":"completed","job_name":"Manually downloaded"}`
						}
					case "GET/api/movies/history":
						io.WriteString(w, `{"data":[{"action":2,"provider":"site","subs_id":"new",`+
							`"subtitles_path":"/media/`+old+`"}]}`)
					case "POST/api/movies/blacklist":
						blocked = r.FormValue("subs_id")
						os.Remove(filepath.Join(media, onDisk(r.FormValue("subtitles_path"))))
					default:
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					}
				}))
			defer service.Close()
			r := replacer{
				server: newServer(Services{Bazarr: bazarr.New(service.URL, "key")}),
				media:  media, library: bazarr.Films, titleID: 7,
				video:    bazarr.Video{ID: 7, Files: []bazarr.File{{Path: "/media/" + old}}},
				language: bazarr.Languages[0],
			}
			err := r.replace(context.Background(), bazarr.Found{},
				map[string]bazarr.Origin{"/media/" + old: {Provider: "site", ID: "old"}})
			wantText, wantBlocked := "new", "old"
			if fails {
				wantText, wantBlocked = "old", ""
			}
			if (err != nil) != fails {
				t.Errorf("error: %v", err)
			}
			if text, _ := os.ReadFile(file); string(text) != wantText {
				t.Errorf("the subtitle is %q, want %q", text, wantText)
			}
			if blocked != wantBlocked {
				t.Errorf("blocked %q, want %q", blocked, wantBlocked)
			}
			if _, err := os.Lstat(filepath.Join(media, second)); !os.IsNotExist(err) {
				t.Errorf("the second name is still there: %v", err)
			}
		})
	}
}
