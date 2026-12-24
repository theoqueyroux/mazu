// Package host checks what mazu needs from the machine and finds its programs.
package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/theoqueyroux/mazu/internal/docker"
)

const (
	dockerStart = 3 * time.Minute
	dockerRetry = time.Second
)

// UseProgramFolders adds the folders of Homebrew, Docker Desktop and Tailscale to PATH. Programs
// that launchd or another app starts do not get them.
func UseProgramFolders() error {
	path := os.Getenv("PATH")
	for _, folder := range []string{
		"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(os.Getenv("HOME"), ".docker/bin"),
		"/Applications/Docker.app/Contents/Resources/bin",
		"/Applications/Tailscale.app/Contents/MacOS", "/usr/bin", "/bin", "/usr/sbin", "/sbin",
	} {
		if !slices.Contains(filepath.SplitList(path), folder) {
			path += ":" + folder
		}
	}
	return os.Setenv("PATH", path)
}

// Check reports what is missing, with the command that fixes it.
func Check(ctx context.Context) error {
	if os.Getuid() == 0 {
		return errors.New("run mazu as your own user, not as root")
	}
	if runtime.GOARCH != "arm64" {
		return errors.New("mazu needs a Mac with Apple silicon")
	}
	if err := exec.CommandContext(ctx, "docker", "compose", "version").Run(); err != nil {
		return errors.New("missing Docker Desktop; install it and open it once:\n" +
			"  brew install --cask docker-desktop\n  open -a Docker")
	}
	return StartDocker(ctx)
}

// StartDocker opens Docker Desktop if it is closed and waits until it answers.
func StartDocker(ctx context.Context) error {
	client := docker.NewClient()
	if client.Ping(ctx) == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, dockerStart)
	defer cancel()
	// Its own result does not matter, as it fails while another start is under way.
	_ = exec.CommandContext(ctx, "docker", "desktop", "start", "--detach").Run()
	for {
		if client.Ping(ctx) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("could not start Docker Desktop; open it, accept its terms if it asks, " +
				"and try again:\n  open -a Docker")
		case <-time.After(dockerRetry):
		}
	}
}
