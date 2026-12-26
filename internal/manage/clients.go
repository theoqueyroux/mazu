package manage

import (
	"context"
	"fmt"
	"time"

	"github.com/theoqueyroux/mazu/internal/activity"
	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/jellyfin"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// clients talk to the containers directly, past the proxies that would wake them.
type clients struct {
	jellyfin    *jellyfin.Client
	sonarr      *servarr.Sonarr
	radarr      *servarr.Radarr
	prowlarr    *servarr.Prowlarr
	bazarr      *bazarr.Bazarr
	qbittorrent *qbittorrent.Client
	seeding     bool
}

// clients loads the saved configuration to reach every service.
func (m *Manager) clients() (clients, error) {
	configuration, err := m.store.Load()
	if err != nil {
		return clients{}, err
	}
	return newClients(configuration)
}

func newDownloader(login config.Login) (*qbittorrent.Client, error) {
	return qbittorrent.NewClient(address("qbittorrent"), login.Username, login.Password)
}

func newClients(configuration config.Config) (clients, error) {
	downloader, err := newDownloader(configuration.Login)
	if err != nil {
		return clients{}, err
	}
	keys := configuration.APIKeys
	return clients{
		jellyfin:    jellyfin.New(address("jellyfin"), configuration.JellyfinKey),
		sonarr:      servarr.NewSonarr(address("sonarr"), keys["sonarr"]),
		radarr:      servarr.NewRadarr(address("radarr"), keys["radarr"]),
		prowlarr:    servarr.NewProwlarr(address("prowlarr"), keys["prowlarr"]),
		bazarr:      bazarr.New(address("bazarr"), keys["bazarr"]),
		qbittorrent: downloader,
		seeding:     configuration.Seeding,
	}, nil
}

func address(service string) string {
	return fmt.Sprintf("http://127.0.0.1:%d", stack.ByName(service).ContainerPort())
}

// activity returns the most cautious answer of the service and of those that finish its work.
func (c clients) activity(ctx context.Context, service string) (activity.State, error) {
	if _, ok := c.importer(service); ok {
		if state, err := c.downloadActivity(ctx, service); err != nil || !state.MayStop() {
			return state, err
		}
	}
	return c.ownActivity(ctx, service)
}

// readiness is the activity, except that qBittorrent also stays up for downloads that nobody asks
// for now, if the user wants seeding. An update need not wait for those.
func (c clients) readiness(ctx context.Context, service string) (activity.State, error) {
	state, err := c.activity(ctx, service)
	if err != nil || !state.MayStop() || service != "qbittorrent" || !c.seeding {
		return state, err
	}
	sharing, err := c.qbittorrent.IsSharing(ctx)
	if err != nil {
		return activity.Unknown, err
	}
	if sharing {
		return activity.Busy, nil
	}
	return activity.Idle, nil
}

// importDelay is more than the minute in which Sonarr and Radarr learn of a complete download.
const importDelay = 2 * time.Minute

// downloadActivity tells whether an importer has to stay up for one of its downloads, which it only
// learns of with a delay. Once it knows that one is complete, its own queue tells the rest: it need
// not wait until other people have their copy, or for the downloads of the other importer.
func (c clients) downloadActivity(
	ctx context.Context, service string,
) (activity.State, error) {
	torrents, err := c.qbittorrent.Torrents(ctx)
	if err != nil {
		return activity.Unknown, err
	}
	state := activity.Idle // min picks the most cautious state.
	for _, t := range torrents {
		known := time.Since(time.Unix(t.CompletedAt, 0)) > importDelay
		if t.Category == service && (t.IsStopping() || !(t.State.IsShared() && known)) {
			state = min(state, t.Activity())
		}
	}
	return state, nil
}

// ownActivity asks only the service itself, so an answer also shows that it works.
func (c clients) ownActivity(ctx context.Context, service string) (activity.State, error) {
	if app, ok := c.importer(service); ok {
		return app.Activity(ctx)
	}
	switch service {
	case "jellyfin":
		return c.jellyfin.Activity(ctx)
	case "prowlarr":
		return c.prowlarr.Activity(ctx)
	case "bazarr":
		return c.bazarr.Activity(ctx)
	case "qbittorrent":
		return c.qbittorrent.Activity(ctx)
	case "flaresolverr":
		return proxyActivity(ctx, service)
	default:
		return activity.Unknown, fmt.Errorf("no activity check for %q", service)
	}
}

// syncIndexers does nothing for the services that search no indexers.
func (c clients) syncIndexers(ctx context.Context, service string) error {
	app, ok := c.importer(service)
	if !ok {
		return nil
	}
	if err := c.prowlarr.SyncIndexers(ctx); err != nil {
		return err
	}
	return app.ExpectOriginal(ctx)
}
