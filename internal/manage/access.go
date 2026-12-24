package manage

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/supervisor"
	"github.com/theoqueyroux/mazu/internal/tailscale"
)

// access says how other machines reach the services. Its zero value keeps them all out.
type access struct {
	// tailnetName is the DNS name of this machine on the tailnet.
	tailnetName string
	// lanAddress is the address of this machine where Jellyfin listens.
	lanAddress string
	// tailnetProblem is why nothing can be published there now, although the user wants it.
	tailnetProblem error
	// requests is whether Radarr and Sonarr go there too.
	requests bool
}

func (a access) isPrivate() bool { return !a.usesTailnet() && a.lanAddress == "" }

func (a access) usesTailnet() bool { return a.tailnetName != "" || a.tailnetProblem != nil }

// tailnetPorts has the service to watch with and, for people who use no MCP, those that take
// requests. The others stay behind an SSH tunnel.
func tailnetPorts(configuration config.Config, requests bool) []int {
	ports := []int{configuration.Port("jellyfin")}
	if requests {
		ports = append(ports, configuration.Port("radarr"), configuration.Port("sonarr"))
	}
	return ports
}

// planAccess checks that what the user asks for is possible, and changes nothing. A flag that
// is not given keeps the saved choice. The services work without the tailnet, so a problem there
// does not fail the install.
func (m *Manager) planAccess(ctx context.Context, options InstallOptions) (access, error) {
	saved, err := m.store.Load()
	if err != nil && !errors.Is(err, config.ErrNotInstalled) {
		return access{}, err
	}
	plan := access{requests: choose(options.Requests, saved.TailnetRequests)}
	if choose(options.Tailscale, saved.UsesTailnet()) {
		published, problem := tailscale.Check(
			ctx, saved.Tailnet, tailnetPorts(saved, plan.requests))
		plan.tailnetName, plan.tailnetProblem = published.Name, problem
	} else if choose(options.Requests, false) {
		return access{}, errors.New("--requests only works together with --tailscale")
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
	if err := m.saveChoices(plan); err != nil {
		return config.Config{}, err
	}
	if !plan.usesTailnet() {
		m.withdraw(ctx) // stillPublished tells about a failure, and the next install tries again.
	} else if err := m.retirePorts(ctx); err != nil {
		return config.Config{}, err
	}
	if plan.lanAddress == "" {
		// If somebody is connected, refresh tries again later and tells the user.
		if _, err := m.setLANAddress(ctx, "", false); err != nil {
			return config.Config{}, err
		}
	}
	return m.store.Load()
}

func (m *Manager) saveChoices(plan access) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	configuration.TailnetRequests = plan.requests
	if plan.usesTailnet() {
		configuration.TailnetOff = false
	}
	return m.store.Save(configuration)
}

// retirePorts takes back the rules that mazu made and no longer wants. The ports stay saved where
// Tailscale refuses or gives no answer: stillPublished tells the user, and the next install tries
// again.
func (m *Manager) retirePorts(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	retired := configuration.Tailnet
	retired.Ports = unwantedPorts(configuration)
	if _, err := tailscale.Withdraw(ctx, retired); err != nil {
		return nil
	}
	configuration.Tailnet.Ports = slices.DeleteFunc(configuration.Tailnet.Ports,
		func(port int) bool { return slices.Contains(retired.Ports, port) })
	return m.store.Save(configuration)
}

// unwantedPorts are those with a rule of mazu that the user or this version no longer wants.
func unwantedPorts(configuration config.Config) []int {
	if configuration.TailnetOff {
		return slices.Clone(configuration.Tailnet.Ports)
	}
	wanted := tailnetPorts(configuration, configuration.OpensRequests())
	return slices.DeleteFunc(slices.Clone(configuration.Tailnet.Ports),
		func(port int) bool { return slices.Contains(wanted, port) })
}

// stillPublished returns how the user removes what retirePorts and withdraw could not, or "".
func (m *Manager) stillPublished(ctx context.Context) string {
	configuration, err := m.store.Load()
	if err != nil {
		return ""
	}
	// Earlier versions published Prowlarr too, not always with a record of it.
	ports := append(unwantedPorts(configuration), configuration.Port("prowlarr"))
	slices.Sort(ports)
	commands := tailscale.MadeByHand(ctx, tailscale.Published{}, slices.Compact(ports))
	if commands == "" && configuration.TailnetOff {
		return "\nThe tailnet rules of mazu are NOT removed, because Tailscale is off or did not " +
			"take the\nchange. Run `mazu install` again once it works.\n"
	}
	if commands == "" {
		return ""
	}
	return fmt.Sprintf("\nServices that mazu no longer publishes are still OPEN on your tailnet. "+
		"To close them,\nrun:\n%s\n", commands)
}

// checkExposure refuses to open an unsafe Jellyfin to other machines, and closes one that is
// open already.
func (m *Manager) checkExposure(ctx context.Context, plan access) error {
	if plan.isPrivate() {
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
		_, closing := m.setLANAddress(ctx, "", true)
		return errors.Join(err, m.withdraw(ctx), closing)
	}
	return nil
}

// openAccess carries out a plan that checkExposure accepted.
func (m *Manager) openAccess(ctx context.Context, plan access) error {
	if plan.lanAddress != "" {
		waits, err := m.setLANAddress(ctx, plan.lanAddress, false)
		if err != nil {
			return fmt.Errorf("open Jellyfin on the local network: %w", err)
		}
		if waits {
			fmt.Fprintf(m.out, "\nJellyfin does not listen on %s yet, because somebody is connected "+
				"to it.\nRun `mazu install` again later to finish this change.\n", plan.lanAddress)
		} else {
			m.explainLAN()
		}
		configuration, err := m.store.Load()
		if err != nil {
			return err
		}
		m.explainFirewall(configuration.Port("jellyfin"))
	}
	if !plan.isPrivate() {
		m.explainStreaming()
	}
	return nil
}

// openTailnet returns what the user still has to do, or "". No problem here is a failure, since
// everything else works already.
func (m *Manager) openTailnet(ctx context.Context, plan access) string {
	err := plan.tailnetProblem
	if plan.tailnetName != "" {
		err = m.publish(ctx)
	}
	if refused, ok := errors.AsType[*tailscale.RootOnly](err); ok {
		return fmt.Sprintf("\nOne step is left. Tailscale lets only root publish here, so to "+
			"open what\nyou chose, run:\n%s\n", refused.Commands())
	}
	if err != nil {
		return fmt.Sprintf("\nEverything works on this machine, but the tailnet is not set up:\n"+
			"%v\nThen run `%s install --tailscale`.\n", err, m.command())
	}
	return ""
}

// publish checks again, because downloading the services left time for changes.
func (m *Manager) publish(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	planned, err := tailscale.Check(
		ctx, configuration.Tailnet, tailnetPorts(configuration, configuration.OpensRequests()))
	if err != nil {
		return err
	}
	// Saved first, so that an interrupted install still knows its rules. Until they exist under a
	// new name of the machine, those under the old one count.
	previous := configuration.Tailnet
	saved := planned
	saved.Ports = slices.Concat(planned.Ports, unwantedPorts(configuration))
	renamed := len(previous.Ports) > 0 && previous.Name != planned.Name
	if renamed {
		saved.Name, saved.Renaming = previous.Name, planned.Name
	}
	configuration.Tailnet = saved
	if err := m.store.Save(configuration); err != nil {
		return err
	}
	if err := tailscale.Publish(ctx, previous, planned); err != nil || !renamed {
		return err
	}
	configuration.Tailnet.Name, configuration.Tailnet.Renaming = planned.Name, ""
	return m.store.Save(configuration)
}

// withdraw takes back every rule of mazu. After a failure, or where only root may do that, they
// stay saved, so that each install tries again and tells the user until they are gone.
func (m *Manager) withdraw(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	changed, err := tailscale.Withdraw(ctx, configuration.Tailnet)
	if refused, ok := errors.AsType[*tailscale.RootOnly](err); ok {
		fmt.Fprintf(m.out, "\nStill PUBLISHED on your tailnet, because Tailscale lets only root "+
			"change that here.\nTo stop it, run:\n%s\n\n", refused.Commands())
		configuration.TailnetOff = true
		return m.store.Save(configuration)
	}
	if err != nil {
		configuration.TailnetOff = true
		return errors.Join(err, m.store.Save(configuration))
	}
	for _, port := range changed {
		fmt.Fprintf(m.out, "Tailscale keeps serving port %d: "+
			"its rule changed since mazu made it\n", port)
	}
	configuration.Tailnet, configuration.TailnetOff = tailscale.Published{}, false
	return m.store.Save(configuration)
}

// setLANAddress makes Jellyfin listen on address as well, or only on loopback when it is empty.
// That ends every connection, so unless cutOff is set it waits for a later refresh while there are
// any.
func (m *Manager) setLANAddress(
	ctx context.Context, address string, cutOff bool,
) (waits bool, err error) {
	configuration, err := m.store.Load()
	if err != nil {
		return false, err
	}
	const jellyfin = "jellyfin"
	if configuration.LANAddress == address && !cutOff {
		// An earlier change may still wait.
		if stale, err := supervisor.StaleListener(ctx, jellyfin); err != nil || !stale {
			return false, err
		}
	}
	configuration.LANAddress = address
	if err := m.writeFiles(ctx, configuration); err != nil {
		return false, err
	}
	// Saved first, because an agent reads there where to listen.
	if err := m.store.Save(configuration); err != nil {
		return false, err
	}
	if !cutOff && supervisor.RelistenCutsOff {
		state, err := proxyActivity(ctx, jellyfin)
		if err != nil {
			return false, err
		}
		waits = !state.MayStop()
	}
	if !waits {
		if err := supervisor.Relisten(ctx, jellyfin, cutOff); err != nil {
			return false, err
		}
	}
	return waits, nil
}

// forgetAccess closes everything, so that a later install starts private again. Tailscale may
// be stopped or gone, which must not prevent an uninstall.
func (m *Manager) forgetAccess(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	byHand := tailscale.MadeByHand(
		ctx, configuration.Tailnet,
		append(tailnetPorts(configuration, true), configuration.Port("prowlarr")))
	if byHand != "" {
		fmt.Fprintf(m.out, "\nThe tailnet rules that you made for mazu stay, and work again after "+
			"a new install.\nTo remove them, run:\n%s\n\n", byHand)
	}
	if err := m.withdraw(ctx); err != nil {
		fmt.Fprintf(m.out, "The tailnet rules of mazu stay and lead nowhere: %v\n"+
			"Remove them later with:\n", err)
		for _, port := range configuration.Tailnet.Ports {
			fmt.Fprintf(m.out, "  tailscale serve --http=%d --set-path=/ off\n", port)
		}
	}
	configuration, err = m.store.Load()
	if err != nil {
		return err
	}
	configuration.LANAddress, configuration.TailnetRequests = "", false
	return m.store.Save(configuration)
}
