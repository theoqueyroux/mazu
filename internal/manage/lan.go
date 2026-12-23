package manage

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
)

// findLANAddress returns the private IPv4 address of the interface that leads to the router.
// One address, unlike all of them, leaves out VPNs, containers and public networks.
func findLANAddress() (string, error) {
	table, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return "", err
	}
	for _, name := range defaultInterfaces(string(table)) {
		address, err := privateAddress(name)
		if err != nil {
			return "", err
		}
		if address != "" {
			return address, nil
		}
	}
	return "", errors.New("this machine has no private IPv4 address on a network with a router; " +
		"connect it to the network of the TV")
}

// defaultInterfaces lists the interfaces with a default route in a table of the format of
// /proc/net/route, whose main entries VPNs leave alone or hold on point-to-point interfaces.
func defaultInterfaces(table string) []string {
	const everywhere = "00000000"
	var names []string
	for line := range strings.Lines(table) {
		fields := strings.Fields(line) // Interface, destination, gateway, ..., mask.
		if len(fields) > 7 && fields[1] == everywhere && fields[7] == everywhere {
			names = append(names, fields[0])
		}
	}
	return names
}

// privateAddress returns nothing for an interface that is a tunnel or has no such address.
func privateAddress(name string) (string, error) {
	device, err := net.InterfaceByName(name)
	if err != nil {
		return "", err
	}
	if device.Flags&net.FlagPointToPoint != 0 {
		return "", nil
	}
	addresses, err := device.Addrs()
	if err != nil {
		return "", err
	}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err != nil {
			return "", err
		}
		if prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			return prefix.Addr().String(), nil
		}
	}
	return "", nil
}

// hasAddress reports whether this machine still has address, which a router may change.
func hasAddress(address string) (bool, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false, err
	}
	for _, current := range addresses {
		if strings.HasPrefix(current.String(), address+"/") {
			return true, nil
		}
	}
	return false, nil
}

func (m *Manager) explainLAN() {
	fmt.Fprint(m.out, "\nJellyfin is open to your local network. "+
		"Give this machine a fixed address in your router,\n"+
		"or run `projpira install` again when it changes.\n")
}

// explainStreaming warns about what Jellyfin has no setting against.
func (m *Manager) explainStreaming() {
	fmt.Fprint(m.out, "\nAnyone who can reach Jellyfin and knows the long ID of a video can "+
		"stream it without login.\n")
}
