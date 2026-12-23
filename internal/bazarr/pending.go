package bazarr

import (
	"context"
	"net/url"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
)

const (
	missingInterval  = 12 * time.Hour
	taskPollInterval = time.Second
)

// Check learns what Sonarr and Radarr have, then starts a search for missing subtitles.
// Both must be awake until Bazarr is idle again.
func (b *Bazarr) Check(ctx context.Context) error {
	if err := b.runTasks(ctx, "update_series", "update_movies"); err != nil {
		return err
	}
	if err := b.waitForIdle(ctx); err != nil {
		return err
	}
	return b.runTasks(ctx,
		"wanted_search_missing_subtitles_series", "wanted_search_missing_subtitles_movies")
}

func (b *Bazarr) runTasks(ctx context.Context, tasks ...string) error {
	for _, task := range tasks {
		if err := b.post(ctx, "/system/tasks", url.Values{"taskid": {task}}); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bazarr) waitForIdle(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(taskPollInterval):
		}
		state, err := b.Activity(ctx)
		if err != nil || state == activity.Idle {
			return err
		}
	}
}

// NextCheck returns when to look for subtitles again, or zero if none is missing.
func (b *Bazarr) NextCheck(ctx context.Context) (time.Time, error) {
	var missing struct{ Episodes, Movies int }
	if err := b.api.Get(ctx, "/badges", &missing); err != nil {
		return time.Time{}, err
	}
	if missing.Episodes+missing.Movies == 0 {
		return time.Time{}, nil
	}
	return time.Now().Add(missingInterval), nil
}
