// Package systemd drives the systemd user manager through systemctl.
package systemd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Unit holds the properties of a unit that mazu acts on.
type Unit struct {
	LoadState   string
	ActiveState string
	// ActiveSince is when the unit last became active, or zero.
	ActiveSince time.Time
}

// Run executes `systemctl --user` with args.
func Run(ctx context.Context, args ...string) error {
	_, err := output(ctx, args...)
	return err
}

// Show returns the state of each unit, in the order given.
func Show(ctx context.Context, units ...string) ([]Unit, error) {
	args := append([]string{
		"show", "--timestamp=unix", "--property=LoadState,ActiveState,ActiveEnterTimestamp", "--",
	}, units...)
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
		case "ActiveEnterTimestamp":
			// Empty when the unit was never active.
			seconds, err := strconv.ParseInt(strings.TrimPrefix(value, "@"), 10, 64)
			if err == nil {
				unit.ActiveSince = time.Unix(seconds, 0)
			}
		}
	}
	return unit
}

func output(ctx context.Context, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	command.Env = environment()
	// Ctrl-C must not cut off what the caller still finishes. It ends the others through ctx.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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

// environment names the runtime directory of the user manager, which SSH and terminal
// multiplexers do not always set.
func environment() []string {
	return append(os.Environ(), fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", os.Getuid()))
}

// Hold keeps units active until the returned function is called or this process ends.
func Hold(ctx context.Context, units ...string) (release func() error, err error) {
	all := strings.Join(units, " ")
	process := exec.CommandContext(ctx, "systemd-run",
		// A unit of its own, connected to this process, that also starts units about to stop.
		"--user", "--quiet", "--collect", "--wait", "--pipe", "--job-mode=replace",
		"--property=Requires="+all, "--property=After="+all,
		// If this process ends before the units are up, nobody reads the line, and the shell would
		// complain in the terminal. cat then ends at once, as its input is closed too.
		"/bin/sh", "-c", "echo held 2>/dev/null; exec cat")
	process.Env = environment()
	process.Stderr = os.Stderr
	// Ctrl-C reaches the whole process group of the terminal; the caller decides when to let go.
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := process.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := process.Start(); err != nil {
		return nil, err
	}
	// systemd keeps the other end open until the units are up, also when systemd-run is gone.
	context.AfterFunc(ctx, func() { stdout.Close() })
	// The line arrives once the units are active; without them, the output just ends.
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		if ctx.Err() != nil {
			process.Wait() // It was killed.
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("start %s: %w; to see why, run:\n"+
			"  journalctl --user --since -5min", all, errors.Join(err, process.Wait()))
	}
	return func() error { return errors.Join(stdin.Close(), process.Wait()) }, nil
}

// HandOver leaves unit to the unit hold, which keeps it up until it is idle. It does nothing if
// unit was stopped meanwhile.
func HandOver(ctx context.Context, unit, hold string) error {
	units, err := Show(ctx, unit)
	if err != nil || units[0].ActiveState != "active" {
		return err
	}
	return Run(ctx, "start", hold)
}
