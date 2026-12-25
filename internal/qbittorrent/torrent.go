package qbittorrent

import "github.com/theoqueyroux/mazu/internal/activity"

// State is what qBittorrent says a torrent is doing.
type State string

// Every state of qBittorrent 5.3. "DL" torrents are incomplete and "UP" ones are complete.
const (
	Downloading        State = "downloading"
	ForcedDownloading  State = "forcedDL"
	StalledDownloading State = "stalledDL"
	QueuedDownloading  State = "queuedDL"
	StoppedDownloading State = "stoppedDL"
	CheckingIncomplete State = "checkingDL"
	FetchingMetadata   State = "metaDL"
	ForcedMetadata     State = "forcedMetaDL"

	Uploading        State = "uploading"
	ForcedUploading  State = "forcedUP"
	StalledUploading State = "stalledUP"
	QueuedUploading  State = "queuedUP"
	StoppedUploading State = "stoppedUP"
	CheckingComplete State = "checkingUP"

	CheckingResumeData State = "checkingResumeData"
	Moving             State = "moving"
	MissingFiles       State = "missingFiles"
	Failed             State = "error"
)

// Activity reports whether stopping qBittorrent would interrupt the torrent. Sending data to
// a peer is busy, but a complete torrent that only waits for peers is idle.
func (s State) Activity() activity.State {
	switch s {
	case Downloading, ForcedDownloading, StalledDownloading, QueuedDownloading,
		CheckingIncomplete, FetchingMetadata, ForcedMetadata,
		Uploading, ForcedUploading, CheckingComplete, CheckingResumeData, Moving:
		return activity.Busy
	case StalledUploading, QueuedUploading, StoppedUploading, StoppedDownloading,
		MissingFiles, Failed:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

// IsShared reports whether the torrent is complete and other people get their copy now.
func (s State) IsShared() bool { return s == Uploading || s == ForcedUploading }

// Forever is what qBittorrent answers for a download without an end in sight.
const Forever = 8640000

// Torrent is one download. Progress goes from 0 to 1.
type Torrent struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	State    State   `json:"state"`
	Progress float64 `json:"progress"`
	Size     int64   `json:"size"`
	Seeders  int     `json:"num_complete"`
	Speed    int64   `json:"dlspeed"` // In bytes a second.

	SecondsLeft int64 `json:"eta"` // Forever when nothing arrives.

	SavePath     string `json:"save_path"`
	DownloadPath string `json:"download_path"`
	CompletedAt  int64  `json:"completion_on"`

	MaxRatio float64 `json:"max_ratio"`   // What applies, wherever it is set.
	OwnRatio float64 `json:"ratio_limit"` // What is set for this one alone; negative for nothing.
}

// Activity is that of its state, except that a download which is about to stop is busy: only then
// can Radarr or Sonarr remove it.
func (t Torrent) Activity() activity.State {
	if t.IsStopping() {
		return activity.Busy
	}
	return t.State.Activity()
}

// IsStopping reports whether a complete download may not be shared, but still is. qBittorrent looks
// every 10 seconds.
func (t Torrent) IsStopping() bool {
	return t.MaxRatio == 0 && (t.State == Uploading || t.State == StalledUploading)
}

// IsKept reports whether a download stopped without being shared, while Radarr or Sonarr may not
// remove it yet.
func (t Torrent) IsKept() bool {
	return t.State == StoppedUploading && t.MaxRatio == 0 && t.OwnRatio != 0
}

// IsUnsettled reports whether the files are being checked or moved, so that they must stay.
func (s State) IsUnsettled() bool {
	switch s {
	case CheckingIncomplete, CheckingComplete, CheckingResumeData, Moving:
		return true
	}
	return false
}
