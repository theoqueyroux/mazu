package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

// A language that was asked for is no proof: an assistant once promised subtitles that no site had.
func TestSubtitlesAreOnlyFoundIfTheyAreThere(t *testing.T) {
	const (
		file   = `{"name":"Portuguese (Brazil)","code2":"pb","path":"/media/a.pt-BR.srt"}`
		inside = `{"name":"Portuguese (Brazil)","code2":"pb","path":null}`
		forced = `{"name":"Portuguese (Brazil)","code2":"pb","path":"/media/a.srt","forced":true}`
		search = `{"job_name":"Searching for missing movies subtitles","status":"running"}`
	)
	tests := map[string]struct{ videos, jobs, want string }{
		"nothing was found": {`{"subtitles":[]}`, "", "not found so far"},
		"a search runs":     {`{"subtitles":[]}`, search, "not there yet, still searching"},
		"Bazarr is late":    {"", "", "not there yet, still searching"},
		"a file":            {`{"subtitles":[` + file + `]}`, "", "found"},
		"in the video":      {`{"subtitles":[` + inside + `]}`, search, "found"},
		"only signs":        {`{"subtitles":[` + forced + `]}`, "", "not found so far"},
		"some episodes": {
			`{"subtitles":[` + file + `]},{"subtitles":[]},{"subtitles":[` + inside + `]}`, "",
			"not found so far (2 of 3 episodes)",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			answers := map[string]string{
				"/api/movies":        `{"data":[` + test.videos + `]}`,
				"/api/system/jobs":   `{"data":[` + test.jobs + `]}`,
				"/api/v3/movie/7":    `{"id":7,"tags":[1]}`,
				"/api/v3/tag":        `[{"id":1,"label":"subtitles-pb"}]`,
				"/api/v3/tag/detail": `[{"id":1,"label":"subtitles-pb"}]`,

				"/api/system/languages/profiles": `[]`,
				"/api/system/settings":           `{}`,
			}
			services := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, answers[r.URL.Path]) }))
			defer services.Close()
			s := newServer(Services{
				Radarr: servarr.NewRadarr(services.URL, "key"), Bazarr: bazarr.New(services.URL, "key"),
			})
			searching := func() (bool, error) { return s.Bazarr.Searching(t.Context()) }
			got := s.subtitlesLine(t.Context(), s.catalogs[film], 7, searching)
			want := "\n- Subtitles: Portuguese (Brazil) " + test.want
			if strings.TrimSpace(got) != strings.TrimSpace(want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
