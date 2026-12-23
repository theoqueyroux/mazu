package manage

import "context"

// downloadWatch tells Sonarr or Radarr as soon as one of its downloads is complete. By
// themselves they only look once a minute.
type downloadWatch struct {
	category string          // The name of the service, which is also its category.
	complete map[string]bool // Hashes; nil until the first look.
	imported bool            // Whether a download completed since that look.
}

func (w *downloadWatch) look(ctx context.Context, clients clients) error {
	refresh := clients.refreshDownloads(w.category)
	if refresh == nil {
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
		if err := refresh(ctx); err != nil {
			return err
		}
		w.imported = true
	}
	w.complete = complete
	return nil
}

// refreshDownloads returns nil for the services that import nothing.
func (c clients) refreshDownloads(service string) func(context.Context) error {
	switch service {
	case "sonarr":
		return c.sonarr.RefreshDownloads
	case "radarr":
		return c.radarr.RefreshDownloads
	default:
		return nil
	}
}
