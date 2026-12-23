package jellyfin

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

func ago(d time.Duration) string {
	return `"` + time.Now().Add(-d).UTC().Format(time.RFC3339Nano) + `"`
}

func pausedFor(d time.Duration) string {
	return `[{"NowPlayingItem":{"Name":"a"},"TranscodingInfo":{"Bitrate":1},` +
		`"PlayState":{"IsPaused":true},"LastPausedDate":` + ago(d) + `}]`
}

func transcodingSince(d time.Duration) string {
	return `[{"TranscodingInfo":{"Bitrate":1},"LastActivityDate":` + ago(d) + `}]`
}

func TestActivity(t *testing.T) {
	const (
		tasks   = `[{"State":"Idle"},{"State":"Idle"}]`
		folders = `[{"RefreshStatus":"Idle"}]`
	)
	tests := map[string]struct {
		sessions, tasks, folders string
		want                     activity.State
	}{
		"nobody connected":  {`[]`, tasks, folders, activity.Idle},
		"browsing":          {`[{"PlayState":{}}]`, tasks, folders, activity.Idle},
		"playing":           {`[{"NowPlayingItem":{"Name":"a"}}]`, tasks, folders, activity.Busy},
		"paused recently":   {pausedFor(maxPause / 2), tasks, folders, activity.Busy},
		"paused long ago":   {pausedFor(2 * maxPause), tasks, folders, activity.Idle},
		"transcoding":       {transcodingSince(maxSilence / 2), tasks, folders, activity.Busy},
		"stale transcode":   {transcodingSince(2 * maxSilence), tasks, folders, activity.Idle},
		"scanning":          {`[]`, `[{"State":"Running"}]`, folders, activity.Busy},
		"task stopping":     {`[]`, `[{"State":"Cancelling"}]`, folders, activity.Busy},
		"refreshing":        {`[]`, tasks, `[{"RefreshStatus":"Active"}]`, activity.Busy},
		"sessions fail":     {``, tasks, folders, activity.Unknown},
		"tasks fail":        {`[]`, ``, folders, activity.Unknown},
		"libraries fail":    {`[]`, tasks, ``, activity.Unknown},
		"unexpected answer": {`{}`, tasks, folders, activity.Unknown},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			answers := map[string]string{
				"/Sessions":               test.sessions,
				"/ScheduledTasks":         test.tasks,
				"/Library/VirtualFolders": test.folders,
			}
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if answers[r.URL.Path] == "" {
						w.WriteHeader(http.StatusServiceUnavailable)
					}
					_, _ = w.Write([]byte(answers[r.URL.Path]))
				}))
			defer server.Close()
			got, err := New(server.URL, "key").Activity(t.Context())
			if got != test.want || (err != nil) != (test.want == activity.Unknown) {
				t.Errorf("got %v, %v; want %v", got, err, test.want)
			}
		})
	}
}

func TestCheckPassword(t *testing.T) {
	tests := map[string]bool{
		"":                             false,
		"short-1A!":                    false,
		"aaaaaaaaaaaaaaaaaaaa":         false,
		"my name is Theo and I":        false,
		"correct horse battery staple": true,
	}
	for password, strong := range tests {
		if err := checkPassword("theo", password); (err == nil) != strong {
			t.Errorf("%q: %v", password, err)
		}
	}
}
