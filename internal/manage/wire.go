package manage

import (
	"context"
	"fmt"
	"strings"

	"github.com/theoqueyroux/projpira/internal/config"
	"github.com/theoqueyroux/projpira/internal/docker"
	"github.com/theoqueyroux/projpira/internal/qbittorrent"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// startWiring runs Wire in a transient unit that keeps every service up until it ends.
func (m *Manager) startWiring(ctx context.Context) error {
	units := make([]string, len(stack.Services))
	for i, s := range stack.Services {
		units[i] = s.Unit()
	}
	all := strings.Join(units, " ")
	return systemd.RunTransient(ctx, m.out, []string{
		"--unit=projpira-wire", "--property=Requires=" + all, "--property=After=" + all,
	}, m.paths.binary, "wire")
}

// Wire connects the running services to each other. Every step may run again.
func (m *Manager) Wire(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	downloader, err := newDownloader(configuration)
	if err != nil {
		return err
	}
	if err := downloader.EnsureCategories(ctx); err != nil {
		return fmt.Errorf("set up qBittorrent: %w", err)
	}
	return nil
}

func newDownloader(configuration config.Config) (*qbittorrent.Client, error) {
	return qbittorrent.NewClient(
		address("qbittorrent"), config.Username, configuration.Password)
}

// address is where projpira itself reaches a service, past the proxy that would wake it.
func address(service string) string {
	return fmt.Sprintf("http://127.0.0.1:%d", stack.ByName(service).ContainerPort())
}

// seed writes the login of qBittorrent, which takes it from nowhere but its own files.
func (m *Manager) seed(ctx context.Context, configuration config.Config) error {
	if err := m.compose(ctx, "--progress", "quiet", "create", "qbittorrent"); err != nil {
		return err
	}
	archive, err := qbittorrent.ConfigArchive(config.Username, configuration.Password)
	if err != nil {
		return err
	}
	return docker.NewClient().Extract(ctx, stack.Project+"-qbittorrent-1",
		"/config", "/config/qBittorrent/qBittorrent.conf", archive)
}
