package manage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/jellyfin"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// startServices gives qBittorrent and Jellyfin their login before anyone can reach them, and keeps
// every service up until release is called. Neither of the two takes a login from its environment,
// and both must be stopped the first time. The others start while Jellyfin is set up.
func (m *Manager) startServices(
	ctx context.Context, configuration config.Config,
) (release func() error, err error) {
	if err := supervisor.ClearFailures(ctx); err != nil {
		return nil, err
	}
	none := func() error { return nil }
	releaseJellyfin, releaseOthers := none, none
	release = func() error { return errors.Join(releaseJellyfin(), releaseOthers()) }
	err = parallel(
		func() error {
			if err := m.setUpJellyfin(ctx, configuration); err != nil {
				return err
			}
			held, err := supervisor.Hold(ctx, "jellyfin")
			if err == nil {
				releaseJellyfin = held
			}
			return err
		},
		func() error {
			if err := m.seedQBittorrent(ctx, configuration); err != nil {
				return err
			}
			held, err := supervisor.Hold(ctx, otherServices()...)
			if err == nil {
				releaseOthers = held
			}
			return err
		},
	)
	if err != nil {
		return nil, errors.Join(err, release())
	}
	return release, nil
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
	const setup = "jellyfin-setup"
	// One that a killed install left running still writes to the same database.
	_, err = docker.NewClient().WaitForExit(ctx, stack.Project, setup)
	if err != nil && !errors.Is(err, docker.ErrNoContainer) {
		return err
	}
	return m.compose(ctx, bytes.NewReader(input), "run", "--rm", "--no-TTY", setup)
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
	configuration.Preference = nil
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
	keys := configuration.APIKeys
	err := parallel(
		func() error { return c.sonarr.Configure(ctx, login) },
		func() error { return c.radarr.Configure(ctx, login) },
	)
	if err != nil {
		return fmt.Errorf("set up Sonarr and Radarr: %w", err)
	}
	outdated := configuration.Preference != nil
	err = parallel(
		func() error { return c.sonarr.AddProfiles(ctx, outdated) },
		func() error { return c.radarr.AddProfiles(ctx, outdated) },
	)
	if err != nil {
		return fmt.Errorf("add the quality profiles to Sonarr and Radarr: %w", err)
	}
	return parallel(
		func() error {
			err := c.prowlarr.Configure(ctx, login, keys["sonarr"], keys["radarr"])
			if err != nil {
				return fmt.Errorf("set up Prowlarr: %w", err)
			}
			return nil
		},
		func() error {
			return c.bazarr.Configure(ctx, bazarr.Setup{
				Username: login.Username, Password: login.Password,
				SonarrKey: keys["sonarr"], RadarrKey: keys["radarr"],
			})
		},
	)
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
