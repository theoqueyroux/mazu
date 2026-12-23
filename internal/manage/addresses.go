package manage

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/projpira/internal/config"
	"github.com/theoqueyroux/projpira/internal/stack"
	"github.com/theoqueyroux/projpira/internal/systemd"
)

// printServices writes one line for each service, whose socket and service units alternate in
// units.
func (m *Manager) printServices(configuration config.Config, units []systemd.Unit) error {
	table := tabwriter.NewWriter(m.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SERVICE\tSTATE\tADDRESS")
	for i, s := range stack.Services {
		fmt.Fprintf(table, "%s\t%s\t%s\n", s.Name, stateOf(units[2*i], units[2*i+1]),
			strings.Join(addresses(configuration, s), "\t"))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	return m.checkLANAddress(configuration.LANAddress)
}

// addresses returns the loopback URL of a service, then those on the tailnet and the LAN.
func addresses(configuration config.Config, service stack.Service) []string {
	urls := []string{serviceURL("127.0.0.1", service.Port)}
	if len(configuration.Tailnet.Ports) > 0 {
		urls = append(urls, serviceURL(configuration.Tailnet.Name, service.Port))
	}
	if configuration.LANAddress != "" && service.Name == "jellyfin" {
		urls = append(urls, serviceURL(configuration.LANAddress, service.Port))
	}
	return urls
}

func serviceURL(host string, port int) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (m *Manager) checkLANAddress(address string) error {
	if address == "" {
		return nil
	}
	current, err := hasAddress(address)
	if err != nil || current {
		return err
	}
	_, err = fmt.Fprintf(m.out, "\nThis machine no longer has the address %s; "+
		"to open Jellyfin on its new one, run `projpira install`\n", address)
	return err
}
