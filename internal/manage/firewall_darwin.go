package manage

import "fmt"

// explainFirewall says how to let other machines reach port.
func (m *Manager) explainFirewall(port int) {
	fmt.Fprintf(m.out, "\nIf a TV cannot connect to port %d, the firewall may block it. "+
		"Allow mazu in\nSystem Settings > Network > Firewall > Options.\n", port)
}
