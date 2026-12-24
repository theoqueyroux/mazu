package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/jellyfin"
	"github.com/theoqueyroux/mazu/internal/stack"
)

func (m *Manager) composeChanges() string {
	return filepath.Join(m.paths.data, "compose-macos.yaml")
}

// composeFiles are read in this order.
func (m *Manager) composeFiles() []string {
	return []string{m.paths.compose(), m.composeChanges(), m.paths.images()}
}

func (m *Manager) writeHostFiles(config.Config) error {
	changes, err := stack.ComposeChanges()
	if err != nil {
		return err
	}
	return files.Write(m.composeChanges(), changes, 0o644)
}

func jellyfinMachine(configuration config.Config) jellyfin.Machine {
	return jellyfin.Machine{
		Library: filepath.Join(configuration.Media, "library"), Converter: "videotoolbox",
	}
}

// networkFile makes Jellyfin listen where only the agent and mazu look for it, from the start.
const networkFile = `<?xml version="1.0" encoding="utf-8"?>
<NetworkConfiguration>
  <InternalHttpPort>%d</InternalHttpPort>
  <LocalNetworkAddresses><string>127.0.0.1</string></LocalNetworkAddresses>
</NetworkConfiguration>
`

// setUpJellyfin creates the administrator, unless there is one.
func (m *Manager) setUpJellyfin(ctx context.Context, configuration config.Config) error {
	n := native{m}
	if n.isSetUp() {
		return nil
	}
	lock, err := lockService(ctx, "jellyfin", func() error { return nil })
	if err != nil {
		return err
	}
	defer lock.Close()
	// One that a killed install left running still writes to the same database.
	if err := n.stop(ctx); err != nil {
		return err
	}
	if err := os.MkdirAll(n.path("data/config"), 0o700); err != nil {
		return err
	}
	network := n.path("data/config/network.xml")
	if _, err := os.Stat(network); errors.Is(err, fs.ErrNotExist) {
		content := fmt.Appendf(nil, networkFile, stack.ByName("jellyfin").ContainerPort())
		if err := files.Write(network, content, 0o600); err != nil {
			return err
		}
	}
	if err := n.setVersion(stack.JellyfinVersion); err != nil {
		return err
	}
	err = n.launch(ctx, true)
	// After an interrupted setup that stored the password, Jellyfin finishes it by itself.
	if err == nil && !n.isSetUp() {
		login := configuration.Login
		err = jellyfin.SetUp(ctx, address("jellyfin"), login.Username, login.Password)
	}
	if err != nil {
		err = fmt.Errorf("set up Jellyfin: %w", err)
	}
	return errors.Join(err, n.stop(context.WithoutCancel(ctx)))
}

// announceImport is needed because Jellyfin does not see the changes that containers make. If it
// sleeps, it looks for them as it wakes.
func (c clients) announceImport(ctx context.Context) { _ = c.jellyfin.Refresh(ctx) }

// solverAddress leads to the agent, which wakes FlareSolverr.
func solverAddress(configuration config.Config) string {
	return fmt.Sprintf("http://host.docker.internal:%d", solverPort(configuration))
}

func solverPort(configuration config.Config) int {
	if port, ok := configuration.Ports["flaresolverr"]; ok {
		return port
	}
	return stack.SolverPort
}

// addHostChoices gives a service another port if its usual one is taken.
func addHostChoices(configuration *config.Config) {
	taken := map[int]bool{}
	usual := map[string]int{}
	for _, s := range stack.Services {
		usual[s.Name] = s.Port
		if s.Name == "flaresolverr" {
			usual[s.Name] = stack.SolverPort
		}
		taken[usual[s.Name]] = true
	}
	for _, s := range stack.Services {
		port := usual[s.Name]
		if isFree(port) {
			continue
		}
		for taken[port] || !isFree(port) {
			port++
		}
		taken[port] = true
		if configuration.Ports == nil {
			configuration.Ports = map[string]int{}
		}
		configuration.Ports[s.Name] = port
	}
}

// isFree also connects, since macOS lets one program listen on an address next to another that
// listens on all of them.
func isFree(port int) bool {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if connection, err := net.Dial("tcp", address); err == nil {
		connection.Close()
		return false
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return false
	}
	return listener.Close() == nil
}
