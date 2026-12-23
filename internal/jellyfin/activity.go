package jellyfin

import (
	"context"
	"slices"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

const (
	// maxPause is how long a paused session keeps the server up: a meal, not a night.
	maxPause = 30 * time.Minute
	// maxSilence is how long a transcode counts after the last request of a client that never
	// reports playback. Jellyfin forgets to clear one that ran to its end, and does not see
	// the requests for its segments, so this must outlast a film.
	maxSilence = 4 * time.Hour
)

type session struct {
	NowPlayingItem   *struct{}
	TranscodingInfo  *struct{}
	PlayState        struct{ IsPaused bool }
	LastPausedDate   *time.Time
	LastActivityDate *time.Time
}

func (s session) busy(now time.Time) bool {
	if s.NowPlayingItem != nil {
		return !s.PlayState.IsPaused || within(now, s.LastPausedDate, maxPause)
	}
	return s.TranscodingInfo != nil && within(now, s.LastActivityDate, maxSilence)
}

// within reports whether since is less than limit ago. An unknown time counts as recent.
func within(now time.Time, since *time.Time, limit time.Duration) bool {
	return since == nil || now.Sub(*since) < limit
}

// Activity reports Busy while anything plays, transcodes, scans or runs as a scheduled task.
// The state is Unknown whenever the server does not answer every question.
//
// It cannot see a client that streams the original file without reporting playback, nor the
// minute Jellyfin waits before it acts on a change that Sonarr or Radarr reported.
func (c *Client) Activity(ctx context.Context) (activity.State, error) {
	for _, check := range []func(context.Context) (bool, error){
		c.anySessionBusy, c.anyTaskRunning, c.anyLibraryRefreshing,
	} {
		busy, err := check(ctx)
		if err != nil {
			return activity.Unknown, err
		}
		if busy {
			return activity.Busy, nil
		}
	}
	return activity.Idle, nil
}

func (c *Client) anySessionBusy(ctx context.Context) (bool, error) {
	var sessions []session
	err := c.api.Get(ctx, "/Sessions", &sessions)
	now := time.Now()
	return slices.ContainsFunc(sessions, func(s session) bool { return s.busy(now) }), err
}

func (c *Client) anyTaskRunning(ctx context.Context) (bool, error) {
	var tasks []struct{ State string }
	err := c.api.Get(ctx, "/ScheduledTasks", &tasks)
	return slices.ContainsFunc(tasks, func(t struct{ State string }) bool {
		return t.State != "Idle"
	}), err
}

func (c *Client) anyLibraryRefreshing(ctx context.Context) (bool, error) {
	folders, err := c.virtualFolders(ctx)
	return slices.ContainsFunc(folders, func(f virtualFolder) bool {
		return f.RefreshStatus != "Idle"
	}), err
}
