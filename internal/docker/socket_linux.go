package docker

import (
	"fmt"
	"os"
)

// Socket is the path of the rootless daemon's API socket. It is never the rootful one.
func Socket() string { return fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid()) }
