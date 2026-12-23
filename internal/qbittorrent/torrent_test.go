package qbittorrent

import (
	"testing"

	"github.com/theoqueyroux/projpira/internal/activity"
)

func TestUnknownStateMayNotStop(t *testing.T) {
	for _, state := range []State{"", "unknown", "addedByALaterVersion"} {
		if got := state.Activity(); got != activity.Unknown {
			t.Errorf("%q: got %v, want Unknown", state, got)
		}
	}
}

func TestCheckCancelProtectsFinishedAndForeignFiles(t *testing.T) {
	partial := Torrent{
		State: StalledDownloading, Progress: 0.5, CompletedAt: -1,
		SavePath: "/media/downloads/radarr", DownloadPath: "/media/downloads/incomplete",
	}
	if err := partial.checkCancel(); err != nil {
		t.Errorf("partial download: %v", err)
	}
	for name, change := range map[string]func(*Torrent){
		"complete":           func(t *Torrent) { t.Progress = 1 },
		"rechecked":          func(t *Torrent) { t.CompletedAt = 1 },
		"being checked":      func(t *Torrent) { t.State = CheckingResumeData },
		"saved outside":      func(t *Torrent) { t.SavePath = "/media/downloads/../../config" },
		"similar folder":     func(t *Torrent) { t.SavePath = "/media/downloads2" },
		"downloaded outside": func(t *Torrent) { t.DownloadPath = "/config" },
	} {
		torrent := partial
		change(&torrent)
		if err := torrent.checkCancel(); err == nil {
			t.Errorf("%s: cancelling it was allowed", name)
		}
	}
}
