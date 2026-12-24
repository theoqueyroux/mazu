package manage

import (
	"os"
	"strings"
)

// defaultInterfaces lists the interfaces with a default route in /proc/net/route, whose main
// entries VPNs leave alone or hold on point-to-point interfaces.
func defaultInterfaces() ([]string, error) {
	table, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil, err
	}
	const everywhere = "00000000"
	var names []string
	for line := range strings.Lines(string(table)) {
		fields := strings.Fields(line) // Interface, destination, gateway, ..., mask.
		if len(fields) > 7 && fields[1] == everywhere && fields[7] == everywhere {
			names = append(names, fields[0])
		}
	}
	return names, nil
}
