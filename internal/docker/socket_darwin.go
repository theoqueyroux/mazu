package docker

import (
	"os"
	"path/filepath"
)

// Socket is where Docker Desktop listens for its user. It needs no link in /var/run, which only an
// administrator can make.
func Socket() string { return filepath.Join(os.Getenv("HOME"), ".docker/run/docker.sock") }
