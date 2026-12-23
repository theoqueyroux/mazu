// Package systemd drives the systemd user manager through systemctl.
package systemd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Unit holds the properties of a unit that projpira acts on.
type Unit struct {
	LoadState   string
	ActiveState string
}

// Run executes `systemctl --user` with args.
func Run(ctx context.Context, args ...string) error {
	_, err := output(ctx, args...)
	return err
}

// Show returns the state of each unit, in the order given.
func Show(ctx context.Context, units ...string) ([]Unit, error) {
	args := append([]string{"show", "--property=LoadState,ActiveState", "--"}, units...)
	text, err := output(ctx, args...)
	if err != nil {
		return nil, err
	}
	blocks := strings.Split(strings.TrimSpace(text), "\n\n")
	if len(blocks) != len(units) {
		return nil, fmt.Errorf("systemctl show: got %d units, want %d", len(blocks), len(units))
	}
	states := make([]Unit, len(units))
	for i, block := range blocks {
		states[i] = parseUnit(block)
	}
	return states, nil
}

func parseUnit(block string) Unit {
	var unit Unit
	for line := range strings.Lines(block) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "LoadState":
			unit.LoadState = value
		case "ActiveState":
			unit.ActiveState = value
		}
	}
	return unit
}

func output(ctx context.Context, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	// SSH and terminal multiplexers do not always set the runtime directory of the user manager.
	command.Env = append(os.Environ(), fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		return "", fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return stdout.String(), nil
}

// MountUnit returns the name of the mount unit for the mount point path.
func MountUnit(ctx context.Context, path string) (string, error) {
	command := exec.CommandContext(ctx, "systemd-escape", "--path", "--suffix=mount", path)
	name, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("systemd-escape %s: %w", path, err)
	}
	return strings.TrimSpace(string(name)), nil
}
