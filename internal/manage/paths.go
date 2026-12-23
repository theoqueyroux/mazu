package manage

import (
	"os"
	"path/filepath"
)

// paths locates everything pira writes. The systemd user manager does not see the
// XDG variables of a login shell, so these are the defaults rather than their values.
type paths struct {
	binary string
	data   string
	units  string
	// mounts is the file that describes the downloads mount to Docker.
	mounts string
	// stamps is where systemd notes when a persistent timer last ran.
	stamps string
}

func newPaths() (paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return paths{}, err
	}
	return paths{
		binary: filepath.Join(home, ".local/bin/pira"),
		data:   filepath.Join(home, ".local/share/pira"),
		units:  filepath.Join(home, ".config/systemd/user"),
		mounts: filepath.Join(home, ".config/cdi/pira.json"),
		stamps: filepath.Join(home, ".local/share/systemd/timers"),
	}, nil
}

func (p paths) compose() string { return filepath.Join(p.data, "compose.yaml") }

// images is a second Compose file, which names the image of each service.
func (p paths) images() string { return filepath.Join(p.data, "images.json") }

// wake holds the sockets that containers can wake services with.
func (p paths) wake() string { return filepath.Join(p.data, "wake") }

func (p paths) backups() string { return filepath.Join(p.data, "backups") }

// pending describes the update that has not proved itself yet.
func (p paths) pending() string { return filepath.Join(p.data, "update.json") }
