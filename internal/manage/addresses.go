package manage

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/theoqueyroux/projpira/internal/config"
	"github.com/theoqueyroux/projpira/internal/mcp"
	"github.com/theoqueyroux/projpira/internal/stack"
)

// printServices writes one line for each service.
func (m *Manager) printServices(configuration config.Config, services []mcp.Service) error {
	table := tabwriter.NewWriter(m.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SERVICE\tSTATE\tADDRESS")
	for _, s := range services {
		fmt.Fprintf(table, "%s\t%s\t%s\n", s.Name, s.State, strings.Join(s.Addresses, "\t"))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	return m.checkLANAddress(configuration.LANAddress)
}

// addresses returns the loopback URL of a service, then those on the tailnet and the LAN.
func addresses(configuration config.Config, service stack.Service) []string {
	urls := []string{serviceURL("127.0.0.1", service.Port)}
	if slices.Contains(configuration.Tailnet.Ports, service.Port) {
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
