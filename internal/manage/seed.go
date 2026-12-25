package manage

import (
	"context"
	"errors"

	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// ShowSeeding tells whether complete downloads are shared.
func (m *Manager) ShowSeeding(context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	m.printSeeding(configuration.Seeding)
	other := [2]string{" seed on", "share them"}
	if configuration.Seeding {
		other = [2]string{" seed off", "stop sharing them"}
	}
	m.printSteps([][2]string{{underHome(m.command()) + other[0], other[1]}})
	return nil
}

func (m *Manager) printSeeding(on bool) {
	if on {
		m.printFact("seeding", "on: complete downloads are shared up to 1:1, or until a week without "+
			"activity")
		return
	}
	m.printFact("seeding", "off: downloads stop once they are complete")
}

// SetSeeding decides whether complete downloads are shared, also those that are there already.
func (m *Manager) SetSeeding(ctx context.Context, on bool) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	if err := media.CheckMounted(configuration.Media, configuration.MediaID); err != nil {
		return err
	}
	states, err := supervisor.Show(ctx, "qbittorrent")
	if err != nil {
		return err
	}
	if states[0] == supervisor.Off {
		return errors.New("mazu is turned off\ntry         mazu up")
	}
	// Saved first, so that `mazu install` finishes what an interruption leaves.
	configuration.Seeding = on
	if err := m.store.Save(configuration); err != nil {
		return err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	awake := []string{"qbittorrent"}
	if !on {
		awake = []string{"radarr", "sonarr"} // They remove what is in the library.
	}
	if err := m.whileAwake(ctx, func() error {
		return clients.qbittorrent.SetSeeding(ctx, on)
	}, awake...); err != nil {
		return err
	}
	// What keeps it up may have begun before the change.
	if err := supervisor.KeepAgain(ctx, "qbittorrent"); err != nil {
		return err
	}
	m.printSeeding(on)
	return nil
}

// isSeeding reports whether qBittorrent has to go on after a restart of the machine.
func (m *Manager) isSeeding() bool {
	configuration, err := m.store.Load()
	return err == nil && configuration.Seeding &&
		media.CheckMounted(configuration.Media, configuration.MediaID) == nil
}
