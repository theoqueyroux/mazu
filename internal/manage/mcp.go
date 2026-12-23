package manage

import (
	"context"

	"github.com/theoqueyroux/pira/internal/mcp"
	"github.com/theoqueyroux/pira/internal/media"
	"github.com/theoqueyroux/pira/internal/qbittorrent"
)

// MCP serves an AI assistant on standard input and output until it disconnects.
func (m *Manager) MCP(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	return mcp.Serve(ctx, mcp.Services{
		Radarr:   clients.radarr,
		Sonarr:   clients.sonarr,
		Prowlarr: clients.prowlarr,
		QBittorrent: func() (*qbittorrent.Client, error) {
			clients, err := m.clients()
			return clients.qbittorrent, err
		},
		States: func(ctx context.Context) ([]mcp.Service, error) {
			return serviceStates(ctx, configuration)
		},
		CheckMedia: func() error {
			return media.CheckMounted(configuration.Media, configuration.MediaID)
		},
	})
}
