package servarr

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

// refreshDownloads is the command, and the task, that updates the queue.
const refreshDownloads = "RefreshMonitoredDownloads"

// grabDelay covers the 5 seconds that a download takes to show up in the queue after the
// search that started it.
const grabDelay = 10 * time.Second

type command struct {
	ID     int
	Name   string
	Status commandStatus
	Ended  time.Time
}

func (c command) activity() activity.State {
	grabs := c.Name == "RssSync" || strings.HasSuffix(c.Name, "Search")
	if grabs && time.Since(c.Ended) < grabDelay {
		return activity.Busy
	}
	return c.Status.activity()
}

type commandStatus string

const (
	commandQueued    commandStatus = "queued"
	commandStarted   commandStatus = "started"
	commandCompleted commandStatus = "completed"
	commandFailed    commandStatus = "failed"
	commandAborted   commandStatus = "aborted"
	commandCancelled commandStatus = "cancelled"
	commandOrphaned  commandStatus = "orphaned"
)

func (s commandStatus) activity() activity.State {
	switch s {
	case commandQueued, commandStarted:
		return activity.Busy
	case commandCompleted, commandFailed, commandAborted, commandCancelled, commandOrphaned:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

// Activity reports whether the app runs any command, from a search to a backup.
func (a *app) Activity(ctx context.Context) (activity.State, error) {
	var commands []command
	if err := a.api.Get(ctx, "/command", &commands); err != nil {
		return activity.Unknown, err
	}
	state := activity.Idle // min picks the most cautious state.
	for _, c := range commands {
		state = min(state, c.activity())
	}
	return state, nil
}

// Activity reports whether the app runs a command or still has to finish a download.
// It cannot see downloads while qBittorrent sleeps, so ask qBittorrent first.
func (l *library) Activity(ctx context.Context) (activity.State, error) {
	seen, err := l.hasSeenDownloads(ctx)
	if err != nil || !seen {
		return activity.Unknown, err
	}
	// The queue is read first: an item that leaves it meanwhile shows up as a command.
	queue, err := l.Queue(ctx)
	if err != nil {
		return activity.Unknown, err
	}
	state, err := l.app.Activity(ctx)
	if err != nil {
		return activity.Unknown, err
	}
	for _, item := range queue {
		state = min(state, item.activity())
	}
	return state, nil
}

// hasSeenDownloads reports whether the app asked its download client for news since it
// started. Until then, up to a minute, its queue is empty whatever is being downloaded.
func (l *library) hasSeenDownloads(ctx context.Context) (bool, error) {
	start, err := l.startTime(ctx)
	if err != nil {
		return false, err
	}
	var tasks []struct {
		TaskName      string
		LastStartTime time.Time
	}
	if err := l.api.Get(ctx, "/system/task", &tasks); err != nil {
		return false, err
	}
	for _, task := range tasks {
		if task.TaskName == refreshDownloads {
			return task.LastStartTime.After(start), nil
		}
	}
	return false, nil
}

// HasImported reports whether anything reached the library since the app started.
func (l *library) HasImported(ctx context.Context) (bool, error) {
	start, err := l.startTime(ctx)
	if err != nil {
		return false, err
	}
	query := url.Values{"eventType": {eventImported}, "date": {start.Format(time.RFC3339)}}
	var imports []struct{}
	err = l.api.Get(ctx, "/history/since?"+query.Encode(), &imports)
	return len(imports) > 0, err
}

func (l *library) startTime(ctx context.Context) (time.Time, error) {
	var status struct{ StartTime time.Time }
	err := l.api.Get(ctx, "/system/status", &status)
	return status.StartTime, err
}
