package manage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/theoqueyroux/projpira/internal/config"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
	"github.com/theoqueyroux/projpira/internal/tailscale"
)

// access says how other machines reach the services. Its zero value keeps them all out.
type access struct {
	// tailnetName is the DNS name of this machine on the tailnet.
	tailnetName string
	// lanAddress is the address of this machine where Jellyfin listens.
	lanAddress string
}

func ports() []int {
	ports := make([]int, len(stack.Services))
	for i, s := range stack.Services {
		ports[i] = s.Port
	}
	return ports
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
		plan.tailnetName, err = tailscale.Check(ctx, saved.Tailnet, ports())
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

// prepareAccess makes the running services ready for the plan and refuses an unsafe one.
func (m *Manager) prepareAccess(ctx context.Context, plan access) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	clients, err := m.clients()
	if err != nil {
		return err
	}
	err = clients.qbittorrent.ReplaceDomains(
		ctx, hostNames(configuration.Tailnet.Name), hostNames(plan.tailnetName))
	if err != nil {
		return fmt.Errorf("let qBittorrent answer to its tailnet name: %w", err)
	}
	if plan.lanAddress == "" {
		return nil
	}
	login := configuration.Login
	err = clients.jellyfin.CheckExposure(ctx, login.Username, login.Password)
	if err != nil {
		err = fmt.Errorf("keep Jellyfin closed to the local network: %w", err)
		return errors.Join(err, m.setLANAddress(ctx, ""))
	}
	return nil
}

// hostNames returns what a browser may call the machine: its full name, or the first label.
func hostNames(name string) []string {
	if name == "" {
		return nil
	}
	label, _, _ := strings.Cut(name, ".")
	return []string{name, label}
}

// openAccess carries out a plan that prepareAccess accepted.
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
	return nil
}

// publish checks again, because downloading the services left time for changes.
func (m *Manager) publish(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	name, err := tailscale.Check(ctx, configuration.Tailnet, ports())
	if err != nil {
		return err
	}
	// Saved first, so that an interrupted install still knows its rules.
	configuration.Tailnet = tailscale.Published{Name: name, Ports: ports()}
	if err := m.store.Save(configuration); err != nil {
		return err
	}
	return tailscale.Publish(ctx, configuration.Tailnet)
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
			"its rule changed since projpira made it\n", port)
	}
	// The name stays, for qBittorrent to forget it.
	configuration.Tailnet.Ports = nil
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
		fmt.Fprintf(m.out, "The tailnet rules of projpira stay and now lead nowhere: %v\n", err)
	}
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	configuration.LANAddress = ""
	return m.store.Save(configuration)
}
