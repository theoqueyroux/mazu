package supervisor

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/files"
)

const label = "io.github.theoqueyroux.mazu"

// startTime is how long launchd may take to start the agent, which it delays by ten seconds after a
// crash.
const startTime = 20 * time.Second

// launchAgent starts the agent at each login, and again if it fails. It ends without a failure when
// nothing needs it. Jellyfin outlives it, so that a new version of the agent interrupts nobody.
const launchAgent = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" ` +
	`"http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + label + `</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>agent</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>AbandonProcessGroup</key>
  <true/>
  <key>ProcessType</key>
  <string>Interactive</string>
  <key>StandardOutPath</key>
  <string>%[2]s</string>
  <key>StandardErrorPath</key>
  <string>%[2]s</string>
</dict>
</plist>
`

func underHome(path string) (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, path), err
}

// Socket is where the agent answers.
func Socket() (string, error) { return underHome(".local/share/mazu/agent.sock") }

// Log is what the agent prints.
func Log() (string, error) { return underHome("Library/Logs/mazu.log") }

func plist() (string, error) { return underHome("Library/LaunchAgents/" + label + ".plist") }

func isInstalled() (bool, error) {
	path, err := plist()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchctl(ctx context.Context, args ...string) error {
	output, err := exec.CommandContext(ctx, "launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s",
			strings.Join(args, " "), err, bytes.TrimSpace(output))
	}
	return nil
}

func isLoaded(ctx context.Context) bool {
	return launchctl(ctx, "print", domain()+"/"+label) == nil
}

// ensure returns once the agent answers, which it starts if it does not run.
func ensure(ctx context.Context) error {
	connection, err := dial(ctx, 0)
	if err == nil {
		return connection.Close()
	}
	path, err := plist()
	if err != nil {
		return err
	}
	if !isLoaded(ctx) {
		// Another command can load it at the same time, so only the kickstart decides.
		err = launchctl(ctx, "bootstrap", domain(), path)
	}
	if kick := launchctl(ctx, "kickstart", domain()+"/"+label); kick != nil {
		return fmt.Errorf("start the agent of mazu: %w; log in on the screen of this Mac, and "+
			"allow mazu in\nSystem Settings > General > Login Items", errors.Join(err, kick))
	}
	connection, err = dial(ctx, startTime)
	if err != nil {
		return fmt.Errorf("%w; to see why, run:\n  %s", err, LogCommand)
	}
	return connection.Close()
}

// Install starts the agent of this version, or tells the one that runs to hand over to it.
func Install(ctx context.Context, setup Setup) error {
	path, err := plist()
	if err != nil {
		return err
	}
	log, err := Log()
	if err != nil {
		return err
	}
	content := fmt.Appendf(nil, launchAgent, escape(setup.Binary), escape(log))
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(current) > 0 && !bytes.Equal(current, content) {
		if err := unload(ctx); err != nil {
			return err
		}
	}
	if err := files.Write(path, content, 0o644); err != nil {
		return err
	}
	if err := do(ctx, Renew); err != nil {
		return err
	}
	return ensure(ctx)
}

func escape(text string) string {
	var escaped bytes.Buffer
	xml.EscapeText(&escaped, []byte(text)) // A buffer takes everything.
	return escaped.String()
}

func unload(ctx context.Context) error {
	if !isLoaded(ctx) {
		return nil
	}
	return launchctl(ctx, "bootout", domain()+"/"+label)
}

// Uninstall removes the agent.
func Uninstall(ctx context.Context) error {
	if err := unload(ctx); err != nil {
		return err
	}
	path, err := plist()
	if err != nil {
		return err
	}
	log, err := Log()
	if err != nil {
		return err
	}
	return files.Remove(path, log)
}
