package manage

import (
	"os"
	"path/filepath"
)

// paths locates what mazu writes. Neither systemd nor launchd sees the
// XDG variables of a login shell, so these are the defaults rather than their values.
type paths struct {
	binary string
	data   string
	// mounts is the file that describes the downloads mount to Docker.
	mounts string
}

func newPaths() (paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return paths{}, err
	}
	return paths{
		binary: filepath.Join(home, ".local/bin/mazu"),
		data:   filepath.Join(home, ".local/share/mazu"),
		mounts: filepath.Join(home, ".config/cdi/mazu.json"),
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

// jellyfin holds the program and the data of Jellyfin where it runs outside Docker.
func (p paths) jellyfin() string { return filepath.Join(p.data, "jellyfin") }

// self holds what an update of mazu itself needs. A backup of a service leaves the backups out.
func (p paths) self() string { return filepath.Join(p.backups(), "mazu") }

// latest is what mazu last heard about its newest release.
func (p paths) latest() string { return filepath.Join(p.data, "latest.json") }
