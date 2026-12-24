package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// rules is the part of `tailscale serve status --json` that tells who uses a port.
type rules struct {
	TCP map[int]struct{ HTTPS bool }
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
	if _, ok := r.TCP[port]; ok || r.funnels(port) {
		return true
	}
	for _, session := range r.Foreground {
		if session.uses(port) {
			return true
		}
	}
	return false
}

// funnels reports whether whatever is on port is open to the Internet.
func (r rules) funnels(port int) bool {
	for address, allowed := range r.AllowFunnel {
		if allowed && strings.HasSuffix(address, fmt.Sprintf(":%d", port)) {
			return true
		}
	}
	return false
}

// has reports whether the rule for port is exactly what mazu makes on the machine name.
// Rules on other paths of the port may exist next to it.
func (r rules) has(name string, port int) bool {
	handler := r.Web[fmt.Sprintf("%s:%d", name, port)].Handlers["/"]
	_, listening := r.TCP[port]
	return listening && reflect.DeepEqual(handler, map[string]any{"Proxy": target(port)})
}

// keeps reports whether the rule at the root of port is still the one of published, now that the
// machine is called name. After a rename, the user may have made one under the new name, even the
// same, which is not mazu's unless mazu was about to make it.
func (r rules) keeps(published Published, name string, port int) bool {
	if r.handles(name, port) {
		return r.has(name, port) && (name == published.Name || name == published.Renaming)
	}
	return r.has(published.Name, port)
}

func (r rules) handles(name string, port int) bool {
	return r.Web[fmt.Sprintf("%s:%d", name, port)].Handlers["/"] != nil
}

// claim returns the ports that mazu may make its rules on, or has them already. It leaves out a
// port where somebody else made the same rule, which mazu must not remove later, and fails for
// any other use. After a rename, a rule under the old name no longer answers.
func (r rules) claim(ports []int, published Published, name string) ([]int, error) {
	var claimed []int
	var taken []string
	for _, port := range ports {
		known := slices.Contains(published.Ports, port)
		switch {
		case r.funnels(port):
			taken = append(taken, fmt.Sprint(port))
		case !r.uses(port), known && r.keeps(published, name, port):
			claimed = append(claimed, port)
		case !r.has(name, port):
			taken = append(taken, fmt.Sprint(port))
		}
	}
	if len(taken) == 0 {
		return claimed, nil
	}
	return nil, fmt.Errorf("rules of Tailscale that mazu did not make already use port %s; "+
		"to see them, run:\n"+
		"  tailscale serve status --json\n"+
		"then free the port with `tailscale serve --<type>=<port> off`", strings.Join(taken, ", "))
}

// Served returns the address on the tailnet of each loopback port that Tailscale serves, whoever
// made the rule.
func Served(ctx context.Context) (map[int]string, error) {
	current, err := readRules(ctx)
	if err != nil {
		return nil, err
	}
	served := map[int]string{}
	for address, site := range current.Web {
		proxy, _ := site.Handlers["/"]["Proxy"].(string)
		local, err := url.Parse(proxy)
		if err != nil || local.Hostname() != "127.0.0.1" && local.Hostname() != "localhost" {
			continue
		}
		port, err := strconv.Atoi(local.Port())
		if err != nil {
			continue
		}
		served[port] = current.scheme(address) + "://" + address
	}
	return served, nil
}

func (r rules) scheme(address string) string {
	_, port, _ := strings.Cut(address, ":")
	number, err := strconv.Atoi(port)
	if err == nil && r.TCP[number].HTTPS {
		return "https"
	}
	return "http"
}
