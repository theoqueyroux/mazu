package supervisor

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// unitPath uses the default directory, because the systemd user manager does not see the XDG
// variables of a login shell.
func unitPath(unit string) (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config/systemd/user", unit), err
}

func hasUnit(unit string) bool {
	path, err := unitPath(unit)
	if err == nil {
		_, err = os.Lstat(path)
	}
	return !errors.Is(err, fs.ErrNotExist)
}

// Install writes the units.
func Install(ctx context.Context, setup Setup) error {
	units, err := render(ctx, setup)
	if err != nil {
		return err
	}
	for name, content := range units {
		path, err := unitPath(name)
		if err != nil {
			return err
		}
		if err := files.Write(path, content, 0o644); err != nil {
			return err
		}
	}
	return systemd.Run(ctx, "daemon-reload")
}

func render(ctx context.Context, setup Setup) (map[string][]byte, error) {
	proxy, err := host.SocketProxy()
	if err != nil {
		return nil, err
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		return nil, err
	}
	point, err := media.MountPoint(setup.Media)
	if err != nil {
		return nil, err
	}
	mount, err := systemd.MountUnit(ctx, point)
	if err != nil {
		return nil, err
	}
	return stack.Units(stack.Host{
		Binary:        setup.Binary,
		Compose:       strings.Join(append([]string{docker}, setup.Compose...), " "),
		SocketProxy:   proxy,
		MediaMount:    mount,
		WakeDirectory: setup.WakeDirectory,
		LANAddress:    setup.LANAddress,
	})
}

// Uninstall removes the units. Their stop runs the binary, so that must not be gone yet.
func Uninstall(ctx context.Context) error {
	units, err := ownUnits()
	if err != nil {
		return err
	}
	if slices.Contains(units, stack.DockerUnit) {
		if err := systemd.Run(ctx, "stop", stack.DockerUnit); err != nil {
			return err
		}
	}
	var owned []string
	for _, unit := range units {
		path, err := unitPath(unit)
		if err != nil {
			return err
		}
		owned = append(owned, path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, service := range stack.Services {
		// systemd notes there when a persistent timer last ran.
		stamp := "stamp-" + checkTimer(service.Name)
		owned = append(owned, filepath.Join(home, ".local/share/systemd/timers", stamp))
	}
	if err := files.Remove(owned...); err != nil {
		return err
	}
	return systemd.Run(ctx, "daemon-reload")
}

// ownUnits lists the units mazu made that exist, and no other with a similar name.
func ownUnits() ([]string, error) {
	units, err := stack.Units(stack.Host{})
	if err != nil {
		return nil, err
	}
	timers, err := timers()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.AppendSeq(timers, maps.Keys(units)), func(unit string) bool {
		return !hasUnit(unit)
	}), nil
}
