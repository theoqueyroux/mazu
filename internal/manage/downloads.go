package manage

import (
	"context"

	"github.com/theoqueyroux/mazu/internal/activity"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// importer is Sonarr or Radarr, which find downloads and move them into the library.
type importer interface {
	checker
	Activity(ctx context.Context) (activity.State, error)
	RefreshDownloads(ctx context.Context) error
	HasImported(ctx context.Context) (bool, error)
}

func (c clients) importer(service string) (importer, bool) {
	switch service {
	case "sonarr":
		return c.sonarr, true
	case "radarr":
		return c.radarr, true
	default:
		return nil, false
	}
}

// downloadWatch tells Sonarr or Radarr as soon as one of its downloads is complete. By
// themselves they only look once a minute.
type downloadWatch struct {
	category string          // The name of the service, which is also its category.
	complete map[string]bool // Hashes; nil until the first look.
}

func (w *downloadWatch) look(ctx context.Context, clients clients) error {
	importer, ok := clients.importer(w.category)
	if !ok {
		return nil
	}
	torrents, err := clients.qbittorrent.Torrents(ctx)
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
		if err := importer.RefreshDownloads(ctx); err != nil {
			return err
		}
	}
	w.complete = complete
	return nil
}

// startSubtitleSearch makes Bazarr look at what service imported, if anything. Bazarr wakes
// Sonarr and Radarr again, so this does not wait for it.
func (c clients) startSubtitleSearch(ctx context.Context, service string) error {
	importer, ok := c.importer(service)
	if !ok {
		return nil
	}
	if imported, err := importer.HasImported(ctx); err != nil || !imported {
		return err
	}
	return systemd.Run(ctx, "start", "--no-block", "mazu-bazarr-check.service")
}
