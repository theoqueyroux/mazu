package manage

import (
	"context"
	"fmt"
	"io"

	"github.com/theoqueyroux/projpira/internal/qbittorrent"
)

// downloadWatch tells Sonarr or Radarr as soon as one of its downloads is complete.
type downloadWatch struct {
	category string // Empty for the services that import nothing.
	client   *qbittorrent.Client
	notify   func(ctx context.Context) error
	complete map[string]bool // Hashes; nil until the first look.
	imported bool            // Whether a download completed since that look.
}

func (c clients) downloadWatch(service string) *downloadWatch {
	watch := &downloadWatch{client: c.qbittorrent}
	switch service {
	case "sonarr":
		watch.category, watch.notify = service, c.sonarr.RefreshDownloads
	case "radarr":
		watch.category, watch.notify = service, c.radarr.RefreshDownloads
	}
	return watch
}

func (w *downloadWatch) refresh(ctx context.Context, log io.Writer) {
	if w.category == "" {
		return
	}
	if err := w.look(ctx); err != nil {
		// Sonarr and Radarr look by themselves every minute, so this only costs time.
		fmt.Fprintf(log, "look for finished downloads: %v\n", err)
	}
}

func (w *downloadWatch) look(ctx context.Context) error {
	torrents, err := w.client.Torrents(ctx)
	if err != nil {
		return err
	}
	complete, news := map[string]bool{}, false
	for _, t := range torrents {
		if t.Category == w.category && t.Progress >= 1 {
			complete[t.Hash] = true
			news = news || w.complete != nil && !w.complete[t.Hash]
		}
	}
	if news {
		if err := w.notify(ctx); err != nil {
			return err
		}
		w.imported = true
	}
	w.complete = complete
	return nil
}
