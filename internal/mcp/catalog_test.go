package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

// A wrong answer here takes a series out of Sonarr while another season of it is there.
func TestNeededLooksAtEverySeason(t *testing.T) {
	const season1 = "/api/v3/episode?seriesId=7&seasonNumber=1"
	const season2 = "/api/v3/episode?seriesId=7&seasonNumber=2"
	const queue = "/api/v3/queue"
	tests := map[string]struct {
		path, answer string
		want         bool
	}{
		"nothing":               {season1, `[{"hasFile":false}]`, false},
		"another season":        {season2, `[{"hasFile":true}]`, true},
		"downloading":           {queue, `{"totalRecords":1,"records":[{"seriesId":7}]}`, true},
		"another series queued": {queue, `{"totalRecords":1,"records":[{"seriesId":8}]}`, false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			answers := map[string]string{
				"/api/v3/command":  `{"id":1,"status":"completed"}`,
				"/api/v3/series/7": `{"id":7,"seasons":[{"seasonNumber":1},{"seasonNumber":2}]}`,
				queue:              `{}`, season1: `[]`, season2: `[]`,
			}
			answers[test.path] = test.answer
			sonarr := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					answer, ok := answers[r.URL.Path]
					if !ok {
						answer, ok = answers[r.URL.String()]
					}
					if !ok {
						t.Errorf("unexpected request to %s", r.URL)
					}
					io.WriteString(w, answer)
				}))
			defer sonarr.Close()
			needed, err := shows{servarr.NewSonarr(sonarr.URL, "key")}.needed(t.Context(), 7)
			if err != nil || needed != test.want {
				t.Errorf("got %v, %v, want %v", needed, err, test.want)
			}
		})
	}
}

func TestProposesOther(t *testing.T) {
	first := proposal{id: "1", wanted: target{kind: series, id: 7, season: 1}}
	tests := map[string]struct {
		other target
		want  bool
	}{
		"another season": {target{kind: series, id: 7, season: 2}, true},
		"an episode":     {target{kind: series, id: 7, season: 1, episodes: "3"}, true},
		"the same one":   {first.wanted, false},
		"another series": {target{kind: series, id: 8, season: 2}, false},
	}
	for name, test := range tests {
		s := &server{}
		s.proposals.Store("2", proposal{id: "2", wanted: test.other})
		if got := s.proposesOther(first); got != test.want {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
	}
}

func TestFittingIgnoresAYearThatNobodySaid(t *testing.T) {
	found := []match{{ID: 1, Title: "Show", Year: 1989}, {ID: 2, Title: "About Show"}}
	if got := fitting(found, "Show", 0); len(got) != 1 || got[0].ID != 1 {
		t.Errorf("got %v", got)
	}
}
