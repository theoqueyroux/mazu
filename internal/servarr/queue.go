package servarr

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

// DownloadStatus is what the download client, or the wait for it, is doing.
type DownloadStatus string

// The states of a download. The last three are releases the app holds back by itself.
const (
	DownloadUnknown     DownloadStatus = "unknown"
	DownloadQueued      DownloadStatus = "queued"
	DownloadPaused      DownloadStatus = "paused"
	DownloadRunning     DownloadStatus = "downloading"
	DownloadCompleted   DownloadStatus = "completed"
	DownloadFailed      DownloadStatus = "failed"
	DownloadStalled     DownloadStatus = "warning"
	DownloadDelayed     DownloadStatus = "delay"
	DownloadUnavailable DownloadStatus = "downloadClientUnavailable"
	DownloadFallback    DownloadStatus = "fallback"
)

// ImportState is how far a download got on its way into the library.
type ImportState string

// The states of an import. A release that is held back has none.
const (
	ImportNone          ImportState = ""
	ImportDownloading   ImportState = "downloading"
	ImportBlocked       ImportState = "importBlocked"
	ImportPending       ImportState = "importPending"
	ImportRunning       ImportState = "importing"
	ImportDone          ImportState = "imported"
	ImportFailedPending ImportState = "failedPending"
	ImportFailed        ImportState = "failed"
	ImportIgnored       ImportState = "ignored"
)

// Health is whether the app met a problem that only the user can solve.
type Health string

// The healths of a queue item.
const (
	HealthOK      Health = "ok"
	HealthWarning Health = "warning"
	HealthError   Health = "error"
)

// QueueItem is a download on its way into the library.
type QueueItem struct {
	ID           int
	MovieID      int // Zero in Sonarr and for downloads the app cannot match.
	SeriesID     int // Zero in Radarr and for downloads the app cannot match.
	EpisodeID    int // Zero in Radarr and for downloads the app cannot match.
	SeasonNumber int
	DownloadID   string // The hash of the torrent, in capitals.
	Title        Untrusted
	Download     DownloadStatus `json:"status"`
	Import       ImportState    `json:"trackedDownloadState"`
	Health       Health         `json:"trackedDownloadStatus"`
	Size         float64
	SizeLeft     float64
	Finish       time.Time `json:"estimatedCompletionTime"`
	Problem      Untrusted `json:"errorMessage"`
	Problems     []struct {
		Messages []Untrusted
	} `json:"statusMessages"`
}

// activity is Busy while the item moves without the user, and Idle once it waits for them.
func (i QueueItem) activity() activity.State {
	switch i.Import {
	case ImportNone:
		return i.heldBackActivity()
	case ImportDownloading:
		return i.downloadActivity()
	case ImportPending:
		return i.unlessStuck()
	case ImportRunning, ImportFailedPending:
		return activity.Busy
	case ImportBlocked, ImportDone, ImportFailed, ImportIgnored:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

// heldBackActivity is Idle because held back releases are stored until the next RSS sync.
func (i QueueItem) heldBackActivity() activity.State {
	switch i.Download {
	case DownloadDelayed, DownloadUnavailable, DownloadFallback:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

func (i QueueItem) downloadActivity() activity.State {
	switch i.Download {
	case DownloadQueued, DownloadRunning, DownloadStalled:
		return activity.Busy
	case DownloadPaused:
		return activity.Idle
	case DownloadCompleted, DownloadFailed:
		return i.unlessStuck()
	default:
		return activity.Unknown
	}
}

func (i QueueItem) unlessStuck() activity.State {
	switch i.Health {
	case HealthOK:
		return activity.Busy
	case HealthWarning, HealthError:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

// Queue lists every download, also those that match nothing in the library.
func (l *library) Queue(ctx context.Context) ([]QueueItem, error) {
	return all[QueueItem](ctx, &l.app, "/queue", url.Values{l.unknownItems: {"true"}})
}

// FreshQueue first asks qBittorrent for news, which the app itself does once a minute.
func (l *library) FreshQueue(ctx context.Context) ([]QueueItem, error) {
	if err := l.runToEnd(ctx, refreshDownloads, nil); err != nil {
		return nil, err
	}
	return l.Queue(ctx)
}

// eventImported is how the history of both apps numbers a finished import.
const eventImported = "3"

// Imported returns the latest downloads that reached the library, by DownloadID.
func (l *library) Imported(ctx context.Context) (map[string]bool, error) {
	query := url.Values{
		"eventType": {eventImported}, "pageSize": {"200"},
		"sortKey": {"date"}, "sortDirection": {"descending"},
	}
	var events page[struct{ DownloadID string }]
	if err := l.api.Get(ctx, "/history?"+query.Encode(), &events); err != nil {
		return nil, err
	}
	imported := make(map[string]bool, len(events.Records))
	for _, event := range events.Records {
		imported[event.DownloadID] = true
	}
	return imported, nil
}

// Cancel stops a download and deletes what it downloaded, never the library's files. The
// title stays monitored: without a call to Monitor the app may download it again.
// qBittorrent must be awake.
func (l *library) Cancel(ctx context.Context, queueID int) error {
	path := fmt.Sprintf("/queue/%d?removeFromClient=true&blocklist=false", queueID)
	return l.api.Do(ctx, http.MethodDelete, path, nil, nil)
}
