package manage

import (
	"context"
	"errors"
	"fmt"

	"github.com/theoqueyroux/pira/internal/config"
	"github.com/theoqueyroux/pira/internal/stack"
	"github.com/theoqueyroux/pira/internal/systemd"
	"github.com/theoqueyroux/pira/internal/tailscale"
)

// access says how other machines reach the services. Its zero value keeps them all out.
type access struct {
	// tailnetName is the DNS name of this machine on the tailnet.
	tailnetName string
	// lanAddress is the address of this machine where Jellyfin listens.
	lanAddress string
}

// tailnetPorts are those of the service to watch with and the one that takes indexers. Requests
// go through MCP, and the other services stay behind an SSH tunnel.
func tailnetPorts() []int {
	return []int{stack.ByName("jellyfin").Port, stack.ByName("prowlarr").Port}
}

// planAccess checks that what the user asks for is possible, and changes nothing. A flag that
// is not given keeps the saved choice.
func (m *Manager) planAccess(ctx context.Context, options InstallOptions) (access, error) {
	saved, err := m.store.Load()
	if err != nil && !errors.Is(err, config.ErrNotInstalled) {
		return access{}, err
	}
	var plan access
	if choose(options.Tailscale, len(saved.Tailnet.Ports) > 0) {
		plan.tailnetName, err = tailscale.Check(ctx, saved.Tailnet, tailnetPorts())
		if err != nil {
			return access{}, fmt.Errorf("publish on the tailnet, which --tailscale=false "+
				"turns off: %w", err)
		}
	}
	if choose(options.LAN, saved.LANAddress != "") {
		plan.lanAddress, err = findLANAddress()
		if err != nil {
			return access{}, fmt.Errorf("open Jellyfin on the local network, which --lan=false "+
				"turns off: %w", err)
		}
	}
	return plan, nil
}

func choose(flag *bool, saved bool) bool {
	if flag != nil {
		return *flag
	}
	return saved
}

// closeAccess ends what the plan no longer has, before anything else can fail, and returns what is
// left of the configuration.
func (m *Manager) closeAccess(ctx context.Context, plan access) (config.Config, error) {
	if plan.tailnetName == "" {
		if err := m.withdraw(ctx); err != nil {
			return config.Config{}, fmt.Errorf("stop publishing on the tailnet: %w", err)
		}
	}
	if plan.lanAddress == "" {
		if err := m.setLANAddress(ctx, ""); err != nil {
			return config.Config{}, err
		}
	}
	return m.store.Load()
}

// checkExposure refuses to open an unsafe Jellyfin to other machines, and closes one that is
// open already.
func (m *Manager) checkExposure(ctx context.Context, plan access) error {
	if plan == (access{}) {
		return nil
	}
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	login := configuration.Login
	err = clients.jellyfin.CheckExposure(ctx, login.Username, login.Password)
	if err != nil {
		err = fmt.Errorf("keep Jellyfin closed to other machines: %w", err)
		return errors.Join(err, m.withdraw(ctx), m.setLANAddress(ctx, ""))
	}
	return nil
}

// openAccess carries out a plan that checkExposure accepted.
func (m *Manager) openAccess(ctx context.Context, plan access) error {
	if plan.tailnetName != "" {
		if err := m.publish(ctx); err != nil {
			return fmt.Errorf("publish on the tailnet: %w", err)
		}
	}
	if plan.lanAddress != "" {
		if err := m.setLANAddress(ctx, plan.lanAddress); err != nil {
			return fmt.Errorf("open Jellyfin on the local network: %w", err)
		}
		m.explainLAN()
		m.explainFirewall(stack.ByName("jellyfin").Port)
	}
	if plan != (access{}) {
		m.explainStreaming()
	}
	return nil
}

// publish checks again, because downloading the services left time for changes.
func (m *Manager) publish(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	name, err := tailscale.Check(ctx, configuration.Tailnet, tailnetPorts())
	if err != nil {
		return err
	}
	// Saved first, so that an interrupted install still knows its rules.
	previous := configuration.Tailnet
	configuration.Tailnet = tailscale.Published{Name: name, Ports: tailnetPorts()}
	if err := m.store.Save(configuration); err != nil {
		return err
	}
	return tailscale.Publish(ctx, previous, configuration.Tailnet)
}

func (m *Manager) withdraw(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	changed, err := tailscale.Withdraw(ctx, configuration.Tailnet)
	if err != nil {
		return err
	}
	for _, port := range changed {
		fmt.Fprintf(m.out, "Tailscale keeps serving port %d: "+
			"its rule changed since pira made it\n", port)
	}
	configuration.Tailnet = tailscale.Published{}
	return m.store.Save(configuration)
}

// setLANAddress makes Jellyfin listen on address as well, or only on loopback when it is empty.
func (m *Manager) setLANAddress(ctx context.Context, address string) error {
	configuration, err := m.store.Load()
	if err != nil || configuration.LANAddress == address {
		return err
	}
	configuration.LANAddress = address
	if err := m.writeFiles(ctx, configuration); err != nil {
		return err
	}
	if err := systemd.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	socket := stack.ByName("jellyfin").Socket()
	if err := systemd.Run(ctx, "try-restart", socket); err != nil {
		return err
	}
	return m.store.Save(configuration)
}

// forgetAccess closes everything, so that a later install starts private again. Tailscale may
// be stopped or gone, which must not prevent an uninstall.
func (m *Manager) forgetAccess(ctx context.Context) error {
	if err := m.withdraw(ctx); err != nil {
		fmt.Fprintf(m.out, "The tailnet rules of pira stay and now lead nowhere: %v\n", err)
	}
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	configuration.LANAddress = ""
	return m.store.Save(configuration)
}
