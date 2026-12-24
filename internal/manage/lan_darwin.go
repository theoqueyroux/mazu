package manage

import (
	"fmt"
	"os/exec"
	"strings"
)

// defaultInterfaces lists the interfaces with a default route. VPNs hold theirs on point-to-point
// interfaces.
func defaultInterfaces() ([]string, error) {
	table, err := exec.Command("netstat", "-rn", "-f", "inet").Output()
	if err != nil {
		return nil, fmt.Errorf("netstat -rn: %w", err)
	}
	var names []string
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line) // Destination, gateway, flags, interface.
		if len(fields) > 3 && fields[0] == "default" {
			names = append(names, fields[3])
		}
	}
	return names, nil
}
