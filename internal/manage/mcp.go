package manage

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

// MCP serves an AI assistant on standard input and output until it disconnects.
func (m *Manager) MCP(ctx context.Context) error {
	services, err := m.requests()
	if err != nil {
		return err
	}
	return mcp.Serve(ctx, services)
}

// Get downloads a film or series that the user names, once they confirm it.
func (m *Manager) Get(ctx context.Context, order mcp.Order) error {
	services, err := m.requests()
	if err != nil {
		return err
	}
	err = mcp.Get(ctx, services, order, m.out, newPrompt(m.out).pick)
	if errors.Is(err, mcp.ErrNoIndexer) {
		return errors.New("no indexer yet, so there is nowhere to look\n\n" +
			strings.TrimSuffix(listSteps(indexerSteps(underHome(m.command()))), "\n"))
	}
	return err
}

// List shows the library and what is on its way there, or only what has text in its name.
func (m *Manager) List(ctx context.Context, text string) error {
	services, read, err := m.library()
	if err != nil {
		return err
	}
	return mcp.List(ctx, services, read, text, m.out)
}

// Watch shows the same as List and keeps it up to date until no download goes on or the user
// interrupts it. What it showed last stays in the terminal. Elsewhere, only that is written.
func (m *Manager) Watch(ctx context.Context, text string) error {
	services, read, err := m.library()
	if err != nil {
		return err
	}
	screen := newScreen(m.out)
	last, err := mcp.Watch(ctx, services, read, text, screen.show)
	screen.close()
	if err != nil {
		return err
	}
	_, err = io.WriteString(m.out, last)
	return err
}

// library is what it takes to show the library and the downloads.
func (m *Manager) library() (mcp.Services, func() (media.Contents, error), error) {
	configuration, err := m.store.Load()
	if err != nil {
		return mcp.Services{}, nil, err
	}
	services, err := m.requests()
	return services, func() (media.Contents, error) {
		err := media.CheckMounted(configuration.Media, configuration.MediaID)
		if err != nil {
			return media.Contents{}, err
		}
		return media.Read(configuration.Media)
	}, err
}

// Cancel stops the unfinished download that text names and deletes its partial data.
func (m *Manager) Cancel(ctx context.Context, text string) error {
	services, err := m.requests()
	if err != nil {
		return err
	}
	return mcp.Cancel(ctx, services, text, m.out, newPrompt(m.out).choose)
}

// Delete deletes a title of the library with its videos and downloads, once the user confirms it.
func (m *Manager) Delete(ctx context.Context, text string) error {
	if !terminal.IsTerminal() {
		return errors.New("mazu delete asks before it deletes, so run it in a terminal")
	}
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	services, err := m.requests()
	if err != nil {
		return err
	}
	prompt := newPrompt(m.out)
	if err := mcp.Delete(ctx, services, configuration.Media, text, m.out, prompt.choose,
		prompt.ask); err != nil {
		return err
	}
	clients, err := m.clients()
	if err == nil {
		clients.announceImport(ctx) // Jellyfin has to see that the videos are gone, too.
	}
	return err
}

// Subtitles shows and changes the subtitles of a title in the library.
func (m *Manager) Subtitles(ctx context.Context, order mcp.SubtitleOrder) error {
	services, err := m.requests()
	if err != nil {
		return err
	}
	return mcp.Subtitles(ctx, services, order, m.out, newPrompt(m.out).choose)
}

// ReplaceSubtitles gives a film or an episode another subtitle, which the user picks.
func (m *Manager) ReplaceSubtitles(ctx context.Context, order mcp.Replacement) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	services, err := m.requests()
	if err != nil {
		return err
	}
	if err := mcp.ReplaceSubtitles(ctx, services, configuration.Media, order, m.out,
		newPrompt(m.out).choose); err != nil {
		return err
	}
	clients, err := m.clients()
	if err == nil {
		clients.announceImport(ctx) // The new file can have another name.
	}
	return err
}

// requests is what it takes to find and download titles.
func (m *Manager) requests() (mcp.Services, error) {
	configuration, err := m.store.Load()
	if err != nil {
		return mcp.Services{}, err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return mcp.Services{}, err
	}
	return mcp.Services{
		Radarr:   clients.radarr,
		Sonarr:   clients.sonarr,
		Prowlarr: clients.prowlarr,
		Bazarr:   clients.bazarr,
		QBittorrent: func() (*qbittorrent.Client, error) {
			clients, err := m.clients()
			return clients.qbittorrent, err
		},
		// A conversation can outlast a change of the installation, so these read it again.
		States: func(ctx context.Context) ([]mcp.Service, error) {
			configuration, err := m.store.Load()
			if err != nil {
				return nil, err
			}
			seen, err := look(ctx, configuration)
			return seen.services, err
		},
		CheckMedia: func() error {
			configuration, err := m.store.Load()
			if err != nil {
				return err
			}
			return media.CheckMounted(configuration.Media, configuration.MediaID)
		},
		Waiting: func() (map[string]bool, error) {
			configuration, err := m.store.Load()
			if err != nil {
				return nil, err
			}
			return media.Waiting(configuration.Media)
		},
		LastChoice: func() (servarr.Choice, error) {
			configuration, err := m.store.Load()
			return configuration.LastChoice, err
		},
		SaveChoice: m.saveChoice,
		Lock: func(ctx context.Context, name string) (func(), error) {
			lock, err := lockService(ctx, name, func() error { return nil })
			if err != nil {
				return nil, err
			}
			return func() { lock.Close() }, nil
		},
		Claim: claim,
	}, nil
}

func (m *Manager) saveChoice(choice servarr.Choice) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	configuration, err := m.store.Load()
	if err != nil || configuration.LastChoice == choice {
		return err
	}
	configuration.LastChoice = choice
	return m.store.Save(configuration)
}
