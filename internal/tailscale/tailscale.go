// Package tailscale publishes loopback ports to the user's tailnet with the Tailscale CLI. It
// uses the login the machine already has and never asks for a key.
package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// Published records the serve rules mazu made, so that it never touches another one.
type Published struct {
	// Name is the DNS name of the machine when the rules were made.
	Name  string
	Ports []int
	// Renaming is the new name of the machine while the rules are made again under it.
	Renaming string `json:",omitempty"`
}

// DownloadPage says how to install Tailscale.
const DownloadPage = "https://tailscale.com/download/linux"

// Installed reports whether this machine has Tailscale, on a tailnet or not.
func Installed() bool {
	_, err := exec.LookPath("tailscale")
	return !errors.Is(err, exec.ErrNotFound)
}

// Check returns what mazu can publish of ports under the name of this machine. It fails
// when it cannot publish there, or when Tailscale uses one of them for anything else.
func Check(ctx context.Context, published Published, ports []int) (Published, error) {
	name, err := machineName(ctx)
	if err != nil {
		return Published{}, err
	}
	current, err := readRules(ctx)
	if err != nil {
		return Published{}, err
	}
	claimed, err := current.claim(ports, published, name)
	if err != nil {
		return Published{}, err
	}
	return Published{Name: name, Ports: claimed}, nil
}

// Publish makes the rules of published that are missing. Like Check, it only takes over ports
// of previous, since another rule may have appeared after Check.
func Publish(ctx context.Context, previous, published Published) error {
	current, err := readRules(ctx)
	if err != nil {
		return err
	}
	if _, err := current.claim(published.Ports, previous, published.Name); err != nil {
		return err
	}
	var changes [][]string
	for _, port := range published.Ports {
		if !current.has(published.Name, port) {
			changes = append(changes, publish(port))
		}
	}
	return apply(ctx, changes)
}

// Withdraw removes the rules of published. It leaves those that changed since and returns
// their ports.
func Withdraw(ctx context.Context, published Published) (changed []int, err error) {
	if len(published.Ports) == 0 {
		return nil, nil
	}
	// An uninstalled Tailscale serves nothing and must not block mazu.
	if !Installed() {
		return nil, nil
	}
	name, err := machineName(ctx)
	if err != nil {
		return nil, err
	}
	current, err := readRules(ctx)
	if err != nil {
		return nil, err
	}
	var changes [][]string
	for _, port := range published.Ports {
		if !current.uses(port) {
			continue
		}
		if !current.keeps(published, name, port) {
			changed = append(changed, port)
			continue
		}
		// The CLI only finds rules under the current name of the machine, so after a rename the
		// rule is made again first.
		if !current.has(name, port) {
			changes = append(changes, publish(port))
		}
		changes = append(changes, withdraw(port))
	}
	return changed, apply(ctx, changes)
}

// MadeByHand returns the commands that remove the rules on ports that somebody else made just like
// mazu does, or "" if there are none or Tailscale does not tell.
func MadeByHand(ctx context.Context, published Published, ports []int) string {
	name, err := machineName(ctx)
	if err != nil {
		return ""
	}
	current, err := readRules(ctx)
	if err != nil {
		return ""
	}
	var changes [][]string
	for _, port := range ports {
		if !slices.Contains(published.Ports, port) && current.has(name, port) {
			changes = append(changes, withdraw(port))
		}
	}
	return asRoot(changes)
}

func publish(port int) []string {
	return []string{"serve", "--bg", fmt.Sprintf("--http=%d", port), target(port)}
}

// withdraw names the path: without it, this would also remove what the user serves on other
// paths of the port.
func withdraw(port int) []string {
	return []string{"serve", fmt.Sprintf("--http=%d", port), "--set-path=/", "off"}
}

// RootOnly means that Tailscale refused to let this user change its rules. That depends on the
// operator it has and on what the other rules serve.
type RootOnly struct{ commands [][]string }

func (e *RootOnly) Error() string { return "only root may change the rules of Tailscale here" }

// Commands does as root what was refused.
func (e *RootOnly) Commands() string { return asRoot(e.commands) }

func asRoot(commands [][]string) string {
	lines := make([]string, len(commands))
	for i, command := range commands {
		lines[i] = "  sudo tailscale " + strings.Join(command, " ")
	}
	return strings.Join(lines, " &&\n")
}

// apply stops at the first failure.
func apply(ctx context.Context, changes [][]string) error {
	for i, change := range changes {
		_, err := run(ctx, change...)
		if err != nil && isRefused(err) {
			return &RootOnly{changes[i:]}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func isRefused(err error) bool {
	text := err.Error()
	return strings.Contains(text, "must be root") || strings.Contains(text, "ccess denied")
}

func target(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

// machineName fails, with what to do, unless this machine can publish ports.
func machineName(ctx context.Context) (string, error) {
	output, err := run(ctx, "status", "--json", "--peers=false")
	if err != nil {
		return "", err
	}
	var status struct {
		BackendState   string
		Self           struct{ DNSName string }
		CurrentTailnet struct{ MagicDNSEnabled bool }
	}
	if err := json.Unmarshal(output, &status); err != nil {
		return "", fmt.Errorf("read the status of Tailscale: %w", err)
	}
	if err := checkState(status.BackendState); err != nil {
		return "", err
	}
	if !status.CurrentTailnet.MagicDNSEnabled {
		return "", errors.New("the tailnet has no MagicDNS, which gives this machine its name; " +
			"turn it on at https://login.tailscale.com/admin/dns")
	}
	return strings.TrimSuffix(status.Self.DNSName, "."), nil
}

func checkState(state string) error {
	switch state {
	case "Running":
		return nil
	case "Stopped", "NeedsLogin":
		return errors.New("this machine is off the tailnet, stopped or logged out; " +
			"run:\n  sudo tailscale up")
	case "NeedsMachineAuth":
		return errors.New("this machine waits for approval; approve it at " +
			"https://login.tailscale.com/admin/machines")
	default:
		return fmt.Errorf("the tailnet is not ready (%s); try again in a moment", state)
	}
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, "tailscale", args...).Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("missing Tailscale; follow " + DownloadPage +
			" and run:\n  sudo tailscale up")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("tailscale %s: %w: %s",
			strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
	}
	return output, err
}
