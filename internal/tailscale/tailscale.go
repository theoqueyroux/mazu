// Package tailscale publishes loopback ports to the user's tailnet with the Tailscale CLI. It
// uses the login the machine already has and never asks for a key.
package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"os/user"
	"strings"
)

// Published records the serve rules pira made, so that it never touches another one.
type Published struct {
	// Name is the DNS name of the machine when the rules were made.
	Name  string
	Ports []int
}

// Check returns the DNS name of this machine on its tailnet. It fails when the user cannot
// publish ports there, or when Tailscale uses one of them for anything else than published.
func Check(ctx context.Context, published Published, ports []int) (string, error) {
	name, err := machineName(ctx)
	if err != nil {
		return "", err
	}
	current, err := readRules(ctx)
	if err != nil {
		return "", err
	}
	return name, current.checkFree(ports, published, name)
}

// Publish makes the rules of published that are missing. Like Check, it only takes over ports
// of previous, since another rule may have appeared after Check.
func Publish(ctx context.Context, previous, published Published) error {
	current, err := readRules(ctx)
	if err != nil {
		return err
	}
	if err := current.checkFree(published.Ports, previous, published.Name); err != nil {
		return err
	}
	for _, port := range published.Ports {
		if current.has(published.Name, port) {
			continue
		}
		if err := publish(ctx, port); err != nil {
			return err
		}
	}
	return nil
}

// Withdraw removes the rules of published. It leaves those that changed since and returns
// their ports.
func Withdraw(ctx context.Context, published Published) (changed []int, err error) {
	if len(published.Ports) == 0 {
		return nil, nil
	}
	// An uninstalled Tailscale serves nothing and must not block pira.
	if _, err := exec.LookPath("tailscale"); errors.Is(err, exec.ErrNotFound) {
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
	for _, port := range published.Ports {
		if !current.uses(port) {
			continue
		}
		if !current.has(published.Name, port) {
			changed = append(changed, port)
			continue
		}
		if err := withdraw(ctx, port, name != published.Name); err != nil {
			return nil, err
		}
	}
	return changed, nil
}

func publish(ctx context.Context, port int) error {
	_, err := run(ctx, "serve", "--bg", fmt.Sprintf("--http=%d", port), target(port))
	return err
}

// withdraw removes the rule for port. The CLI only finds rules under the current name of the
// machine, so after a rename the rule is made again first.
func withdraw(ctx context.Context, port int, renamed bool) error {
	if renamed {
		if err := publish(ctx, port); err != nil {
			return err
		}
	}
	// Without a path, this would also remove what the user serves on other paths of the port.
	_, err := run(ctx, "serve", fmt.Sprintf("--http=%d", port), "--set-path=/", "off")
	return err
}

func target(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

// machineName fails, with the command to run, unless the user can publish ports.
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
	return strings.TrimSuffix(status.Self.DNSName, "."), checkOperator(ctx)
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

// checkOperator finds a missing permission before the first rule is made.
func checkOperator(ctx context.Context) error {
	account, err := user.Current()
	if err != nil {
		return fmt.Errorf("find the current user: %w", err)
	}
	output, err := run(ctx, "get", "operator")
	if err != nil {
		return err
	}
	switch operator := strings.TrimSpace(string(output)); operator {
	case account.Username:
		return nil
	case "":
		return fmt.Errorf("user %s may not publish services with Tailscale; run:\n"+
			"  sudo tailscale set --operator=%s", account.Username, account.Username)
	default:
		return fmt.Errorf("only user %s may publish services with Tailscale, not %s; "+
			"to change that, run:\n  sudo tailscale set --operator=%s",
			operator, account.Username, account.Username)
	}
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, "tailscale", args...).Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("missing Tailscale; follow " +
			"https://tailscale.com/download/linux and run:\n  sudo tailscale up")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("tailscale %s: %w: %s",
			strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
	}
	return output, err
}
