package manage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/theoqueyroux/pira/internal/bazarr"
	"github.com/theoqueyroux/pira/internal/config"
	"github.com/theoqueyroux/pira/internal/docker"
	"github.com/theoqueyroux/pira/internal/jellyfin"
	"github.com/theoqueyroux/pira/internal/qbittorrent"
	"github.com/theoqueyroux/pira/internal/servarr"
)

// createAccounts gives qBittorrent and Jellyfin their login before anyone can reach them.
// Neither takes one from its environment, and both must be stopped the first time.
func (m *Manager) createAccounts(ctx context.Context, configuration config.Config) error {
	return parallel(
		func() error { return m.seedQBittorrent(ctx, configuration) },
		func() error { return m.setUpJellyfin(ctx, configuration) },
	)
}

func (m *Manager) seedQBittorrent(ctx context.Context, configuration config.Config) error {
	// One that runs has its login, and creating it anew would interrupt its downloads.
	if running, err := isRunning(ctx, "qbittorrent"); err != nil || running {
		return err
	}
	if err := m.compose(ctx, nil, "create", "qbittorrent"); err != nil {
		return err
	}
	login := configuration.Login
	archive, err := qbittorrent.ConfigArchive(login.Username, login.Password)
	if err != nil {
		return err
	}
	return docker.NewClient().Extract(ctx, containerName("qbittorrent"), configDirectory,
		"/config/qBittorrent/qBittorrent.conf", bytes.NewReader(archive))
}

func (m *Manager) setUpJellyfin(ctx context.Context, configuration config.Config) error {
	input, err := jellyfin.SetupInput(configuration.Login.Username, configuration.Login.Password)
	if err != nil {
		return err
	}
	return m.compose(ctx, bytes.NewReader(input),
		"run", "--rm", "--no-TTY", "jellyfin-setup")
}

// wire connects the running services to each other. Every step may run again.
func (m *Manager) wire(ctx context.Context, configuration config.Config) error {
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	if err := m.changeLogins(ctx, clients, configuration); err != nil {
		return err
	}
	jellyfinKey := configuration.JellyfinKey
	if err := parallel(
		func() (err error) {
			jellyfinKey, err = wireJellyfin(ctx, configuration.Login, jellyfinKey)
			return err
		},
		func() error { return clients.wireDownloads(ctx, configuration) },
	); err != nil {
		return err
	}
	configuration.JellyfinKey, configuration.PreviousLogin = jellyfinKey, nil
	return m.store.Save(configuration)
}

// wireJellyfin returns the API key, which it creates the first time.
func wireJellyfin(ctx context.Context, login config.Login, key string) (string, error) {
	if key == "" {
		created, err := jellyfin.Login(
			ctx, address("jellyfin"), login.Username, login.Password)
		if err != nil {
			return "", err
		}
		key = created
	}
	return key, jellyfin.New(address("jellyfin"), key).Configure(ctx)
}

// wireDownloads goes from qBittorrent outwards, because each service tests its connection
// to the previous ones before it saves them.
func (c clients) wireDownloads(ctx context.Context, configuration config.Config) error {
	if err := c.qbittorrent.EnsureCategories(ctx); err != nil {
		return fmt.Errorf("set up qBittorrent: %w", err)
	}
	login := servarr.Login(configuration.Login)
	setup := servarr.Setup{Login: login, QBittorrent: login}
	keys := configuration.APIKeys
	err := parallel(
		func() error { return c.sonarr.Configure(ctx, setup) },
		func() error { return c.radarr.Configure(ctx, setup) },
	)
	if err != nil {
		return fmt.Errorf("set up Sonarr and Radarr: %w", err)
	}
	err = parallel(
		func() error { return c.sonarr.AddPreference(ctx, configuration.Preference) },
		func() error { return c.radarr.AddPreference(ctx, configuration.Preference) },
	)
	if err != nil {
		return fmt.Errorf("set the quality in Sonarr and Radarr: %w", err)
	}
	if err := c.prowlarr.Configure(ctx, login, keys["sonarr"], keys["radarr"]); err != nil {
		return fmt.Errorf("set up Prowlarr: %w", err)
	}
	return c.bazarr.Configure(ctx, bazarr.Setup{
		Username: login.Username, Password: login.Password,
		SonarrKey: keys["sonarr"], RadarrKey: keys["radarr"],
	})
}

// parallel runs every step at once and returns all their errors.
func parallel(steps ...func() error) error {
	failures := make([]error, len(steps))
	var group sync.WaitGroup
	for i, step := range steps {
		group.Go(func() { failures[i] = step() })
	}
	group.Wait()
	return errors.Join(failures...)
}
