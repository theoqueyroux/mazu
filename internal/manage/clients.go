package manage

import (
	"context"
	"fmt"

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
	}, nil
}

func address(service string) string {
	return fmt.Sprintf("http://127.0.0.1:%d", stack.ByName(service).ContainerPort())
}

// activity returns the most cautious answer of the service and of those that finish its work.
func (c clients) activity(ctx context.Context, service string) (activity.State, error) {
	switch service {
	case "jellyfin":
		return c.jellyfin.Activity(ctx)
	case "prowlarr":
		return c.prowlarr.Activity(ctx)
	case "bazarr":
		return c.bazarr.Activity(ctx)
	case "qbittorrent":
		return c.qbittorrent.Activity(ctx)
	case "sonarr":
		return c.withDownloads(ctx, c.sonarr.Activity)
	case "radarr":
		return c.withDownloads(ctx, c.radarr.Activity)
	case "flaresolverr":
		return proxyActivity(ctx, service)
	default:
		return activity.Unknown, fmt.Errorf("no activity check for %q", service)
	}
}

// withDownloads asks qBittorrent first: Sonarr and Radarr learn of a download with a delay,
// and have to stay up to import it.
func (c clients) withDownloads(
	ctx context.Context, own func(context.Context) (activity.State, error),
) (activity.State, error) {
	if state, err := c.qbittorrent.Activity(ctx); err != nil || !state.MayStop() {
		return state, err
	}
	return own(ctx)
}

// syncIndexers does nothing for the services that search no indexers.
func (c clients) syncIndexers(ctx context.Context, service string) error {
	if service != "sonarr" && service != "radarr" {
		return nil
	}
	return c.prowlarr.SyncIndexers(ctx)
}
