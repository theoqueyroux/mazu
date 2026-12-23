package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// rules is the part of `tailscale serve status --json` that tells who uses a port.
type rules struct {
	TCP map[int]any
	// Web maps "<name>:<port>" to the handler of each path.
	Web map[string]struct{ Handlers map[string]map[string]any }
	// AllowFunnel lists each "<name>:<port>" that is open to the Internet once it is served.
	AllowFunnel map[string]bool
	// Foreground holds the rules of every `tailscale serve` that runs in a terminal.
	Foreground map[string]rules
}

func readRules(ctx context.Context) (rules, error) {
	output, err := run(ctx, "serve", "status", "--json")
	if err != nil {
		return rules{}, err
	}
	var current rules
	if err := json.Unmarshal(output, &current); err != nil {
		return rules{}, fmt.Errorf("read the serve rules of Tailscale: %w", err)
	}
	return current, nil
}

// uses reports whether Tailscale listens on port, or would open it to the Internet.
func (r rules) uses(port int) bool {
	if _, ok := r.TCP[port]; ok {
		return true
	}
	for address, allowed := range r.AllowFunnel {
		if allowed && strings.HasSuffix(address, fmt.Sprintf(":%d", port)) {
			return true
		}
	}
	for _, session := range r.Foreground {
		if session.uses(port) {
			return true
		}
	}
	return false
}

// has reports whether the rule for port is exactly what projpira makes on the machine name.
// Rules on other paths of the port may exist next to it.
func (r rules) has(name string, port int) bool {
	handler := r.Web[fmt.Sprintf("%s:%d", name, port)].Handlers["/"]
	_, listening := r.TCP[port]
	return listening && reflect.DeepEqual(handler, map[string]any{"Proxy": target(port)})
}

// checkFree accepts a port that nothing uses, and one that published made. After a rename, a
// rule under the old name no longer answers and counts as free.
func (r rules) checkFree(ports []int, published Published, name string) error {
	var taken []string
	for _, port := range ports {
		ours := slices.Contains(published.Ports, port) &&
			(r.has(published.Name, port) || r.has(name, port))
		if r.uses(port) && !ours {
			taken = append(taken, fmt.Sprint(port))
		}
	}
	if len(taken) == 0 {
		return nil
	}
	return fmt.Errorf("rules of Tailscale that projpira did not make already use port %s; "+
		"to see them, run:\n"+
		"  tailscale serve status --json\n"+
		"then free the port with `tailscale serve --<type>=<port> off`", strings.Join(taken, ", "))
}
