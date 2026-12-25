package mcp

import (
	"context"
	"slices"
	"time"

	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
)

const watchInterval = 3 * time.Second

// Watch gives show what List writes, again and again, until no download goes on by itself or ctx
// ends. It returns the last one, which show did not get if it is the only one.
func Watch(
	ctx context.Context, services Services, read func() (media.Contents, error), text string,
	show func(text string),
) (last string, err error) {
	// Each new client logs in again, and qBittorrent keeps every session for an hour.
	var client *qbittorrent.Client
	connect := services.QBittorrent
	services.QBittorrent = func() (_ *qbittorrent.Client, err error) {
		if client == nil {
			client, err = connect()
		}
		return client, err
	}
	// Only the first and the last look wake services, as each one in between would keep them up.
	var downloads []download
	for wakes := true; ; {
		var seen string
		seen, downloads, err = look(ctx, services, read, text, wakes, downloads)
		if ctx.Err() != nil {
			return last, nil
		}
		if err != nil {
			return last, err
		}
		last = seen
		moves := slices.ContainsFunc(downloads, func(d download) bool { return d.moves })
		if !moves && wakes {
			return last, nil
		}
		if !moves {
			client = nil // It may have failed because the login changed.
		}
		wakes = !moves
		show(last)
		select {
		case <-ctx.Done():
			return last, nil
		case <-time.After(watchInterval):
		}
	}
}
