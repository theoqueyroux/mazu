package servarr

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

func TestQueueItemActivity(t *testing.T) {
	tests := []struct {
		item string
		want activity.State
	}{
		{`{"trackedDownloadState":"downloading","status":"downloading"}`, activity.Busy},
		{`{"trackedDownloadState":"downloading","status":"warning"}`, activity.Busy},
		{`{"trackedDownloadState":"downloading","status":"paused"}`, activity.Idle},
		{`{"trackedDownloadState":"downloading","status":"unheardOf"}`, activity.Unknown},
		{
			`{"trackedDownloadState":"importPending","trackedDownloadStatus":"ok"}`,
			activity.Busy,
		},
		{
			`{"trackedDownloadState":"importPending","trackedDownloadStatus":"warning"}`,
			activity.Idle,
		},
		{`{"trackedDownloadState":"importing"}`, activity.Busy},
		{`{"trackedDownloadState":"importBlocked"}`, activity.Idle},
		{`{"trackedDownloadState":"unheardOf"}`, activity.Unknown},
		{`{"status":"delay"}`, activity.Idle},
		{`{"status":"queued"}`, activity.Unknown},
	}
	for _, test := range tests {
		var item QueueItem
		if err := json.Unmarshal([]byte(test.item), &item); err != nil {
			t.Fatal(err)
		}
		if got := item.activity(); got != test.want {
			t.Errorf("%s: got %d, want %d", test.item, got, test.want)
		}
	}
}

func TestCommandActivity(t *testing.T) {
	now := time.Now()
	tests := []struct {
		command command
		want    activity.State
	}{
		{command{Name: "Backup", Status: commandStarted}, activity.Busy},
		{command{Name: "Backup", Status: commandCompleted, Ended: now}, activity.Idle},
		{command{Name: "MoviesSearch", Status: commandCompleted, Ended: now}, activity.Busy},
		{
			command{Name: "RssSync", Status: commandCompleted, Ended: now.Add(-time.Minute)},
			activity.Idle,
		},
		{command{Name: "Backup", Status: "unheardOf"}, activity.Unknown},
	}
	for _, test := range tests {
		if got := test.command.activity(); got != test.want {
			t.Errorf("%+v: got %d, want %d", test.command, got, test.want)
		}
	}
}

func TestUntrustedCannotControlTheTerminal(t *testing.T) {
	var name Untrusted
	if err := json.Unmarshal([]byte(`"a\u001b[31mb\u202ec\nd"`), &name); err != nil {
		t.Fatal(err)
	}
	if want := Untrusted("a [31mb c d"); name != want {
		t.Errorf("got %q, want %q", name, want)
	}
}
