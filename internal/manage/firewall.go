package manage

import (
	"fmt"
	"os"
)

// firewallCommands maps what a firewall installs to how the user opens a port in it. Reading
// its rules takes root, so projpira cannot tell whether that is needed. Tailscale answers
// before the firewall sees a connection.
var firewallCommands = map[string]string{
	"/usr/sbin/ufw": "sudo ufw allow %d/tcp",
	"/usr/bin/firewall-cmd": "sudo firewall-cmd --permanent --add-port=%d/tcp && " +
		"sudo firewall-cmd --reload",
	"/etc/NIXOS": "networking.firewall.allowedTCPPorts = [ %d ]; # and rebuild",
}

// explainFirewall says how to let other machines reach port.
func (m *Manager) explainFirewall(port int) {
	fmt.Fprintln(m.out, "\nIf a TV cannot connect, a firewall may block it; "+
		"projpira never changes one. Allow it with:")
	known := false
	for path, command := range firewallCommands {
		if _, err := os.Stat(path); err == nil {
			known = true
			fmt.Fprintf(m.out, "  "+command+"\n", port)
		}
	}
	if !known {
		fmt.Fprintf(m.out, "  a rule in your firewall for TCP port %d\n", port)
	}
}
