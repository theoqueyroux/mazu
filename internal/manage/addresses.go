package manage

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/mcp"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/style"
	"github.com/theoqueyroux/mazu/internal/tailscale"
)

const tailnetTimeout = 2 * time.Second

// printServices writes one line for each service, with a column for the tailnet if any is there.
func (m *Manager) printServices(
	configuration config.Config, services []mcp.Service, tailnet map[int]string,
) error {
	shown := slices.ContainsFunc(stack.Services, func(s stack.Service) bool {
		return tailnet[configuration.Port(s.Name)] != ""
	})
	heading := []string{"service", "state", "address"}
	if shown {
		heading = append(heading, "tailnet")
	}
	var rows [][]string
	for _, s := range services {
		there := tailnet[configuration.Port(s.Name)]
		local := slices.DeleteFunc(slices.Clone(s.Addresses), func(address string) bool {
			return address == there
		})
		row := []string{s.Name, s.State, strings.Join(local, ", ")}
		if shown {
			row = append(row, cmp.Or(there, "-"))
		}
		rows = append(rows, row)
	}
	_, err := io.WriteString(m.out, style.Table(heading, rows))
	return err
}

// addresses returns the loopback URL of a service, then those on the tailnet and the LAN.
func addresses(
	configuration config.Config, service stack.Service, tailnet map[int]string,
) []string {
	if service.Client != "" {
		return []string{"only for " + service.Client}
	}
	port := configuration.Port(service.Name)
	urls := []string{serviceURL("127.0.0.1", port)}
	if address := tailnet[port]; address != "" {
		urls = append(urls, address)
	}
	if configuration.LANAddress != "" && service.Name == "jellyfin" {
		urls = append(urls, serviceURL(configuration.LANAddress, port))
	}
	return urls
}

// servedOnTailnet asks Tailscale itself, so that rules made by hand count too.
func servedOnTailnet(ctx context.Context) (map[int]string, error) {
	ctx, cancel := context.WithTimeout(ctx, tailnetTimeout)
	defer cancel()
	return tailscale.Served(ctx)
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
	_, err = fmt.Fprintf(m.out, "\nthis machine no longer has the address %s; "+
		"to open jellyfin on its new one, run `mazu install`\n", address)
	return err
}
