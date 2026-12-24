package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/theoqueyroux/mazu/internal/api"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// runtime is what a service runs in: a container or, for Jellyfin on macOS, nothing.
type runtime interface {
	// start returns once the service is healthy. A patient one leaves it time to migrate.
	start(ctx context.Context, patient bool) error
	stop(ctx context.Context) error
	isRunning(ctx context.Context) (bool, error)
	// isStale reports whether it runs as an earlier version of the files said.
	isStale(ctx context.Context) (bool, error)
	// waitForExit blocks until the service ends and says how.
	waitForExit(ctx context.Context) (how string, err error)
	// lastLogs returns the end of the log.
	lastLogs(ctx context.Context) (string, error)
	// backUp copies the configuration of the stopped service to directory.
	backUp(ctx context.Context, directory string) error
	// restore puts it back. It calls begin once it knows that the backup is complete, before it
	// deletes anything.
	restore(ctx context.Context, directory string, begin func() error) error
}

// container is a service of the Compose file.
type container struct {
	*Manager
	service stack.Service
}

func (c container) start(ctx context.Context, patient bool) error {
	if err := c.compose(ctx, nil, "up", "--detach", "--no-deps", c.service.Name); err != nil {
		return err
	}
	if patient {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, startTimeout)
		defer cancel()
	}
	return docker.NewClient().WaitUntilHealthy(ctx, stack.Project, c.service.Name)
}

func (c container) stop(ctx context.Context) error {
	return c.compose(ctx, nil, "stop", c.service.Name)
}

func (c container) isRunning(ctx context.Context) (bool, error) {
	containers, err := docker.NewClient().Containers(ctx, stack.Project, c.service.Name)
	return len(containers) > 0 && containers[0].Running(), err
}

// isStale only looks at a running container; Compose replaces others as they start.
func (c container) isStale(ctx context.Context) (bool, error) {
	containers, err := docker.NewClient().Containers(ctx, stack.Project, c.service.Name)
	if err != nil || len(containers) == 0 || !containers[0].Running() {
		return false, err
	}
	// Prints the service and its hash.
	output, err := c.docker(ctx, nil, c.composeArgs("config", "--hash", c.service.Name)...)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(output) != c.service.Name+" "+containers[0].ConfigHash(), nil
}

// waitForExit asks again after a failed request, which does not mean that the container is
// gone: returning would stop it. It gives up when Docker itself answers with an error.
func (c container) waitForExit(ctx context.Context) (string, error) {
	for {
		code, err := docker.NewClient().WaitForExit(ctx, stack.Project, c.service.Name)
		_, refused := errors.AsType[*api.StatusError](err)
		if err == nil || refused || errors.Is(err, docker.ErrNoContainer) {
			return fmt.Sprintf("exited on its own with code %d", code), err
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if dockerIsGone(ctx) {
			return "", errGone
		}
		fmt.Fprintf(c.out, "lost sight of the %s container, looking again: %v\n",
			c.service.Name, err)
		if !pause(ctx, retryInterval) {
			return "", ctx.Err()
		}
	}
}

func (c container) lastLogs(ctx context.Context) (string, error) {
	return c.docker(ctx, nil, c.composeArgs(
		"logs", "--no-log-prefix", "--no-color", "--tail", "15", c.service.Name)...)
}

func (c container) backUp(ctx context.Context, directory string) error {
	if c.service.Client != "" {
		return nil // It has no configuration.
	}
	// The volume is read through its container, which does not exist before the first start.
	if err := c.compose(ctx, nil, "create", c.service.Name); err != nil {
		return err
	}
	size, err := docker.NewClient().VolumeSize(ctx, c.service.ConfigVolume())
	if err != nil {
		return err
	}
	if err := checkSpace(size, directory); err != nil {
		return err
	}
	return archiveConfig(ctx, c.service, filepath.Join(directory, configArchive))
}

func (c container) restore(ctx context.Context, directory string, begin func() error) error {
	if c.service.Client != "" {
		return begin()
	}
	// Opened and read before anything is deleted, in case the backup is gone or damaged.
	archive, err := os.Open(filepath.Join(directory, configArchive))
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := checkComplete(archive); err != nil {
		return fmt.Errorf("read the backup %s: %w", archive.Name(), err)
	}
	if err := begin(); err != nil {
		return err
	}
	if err := c.recreateVolume(ctx); err != nil {
		return err
	}
	err = docker.NewClient().WriteArchive(
		ctx, containerName(c.service.Name), configDirectory, archive)
	if err != nil {
		return err
	}
	// Docker leaves the files in memory, where a power loss would take them.
	syscall.Sync()
	return nil
}

// recreateVolume empties the configuration, so that no file of the new version remains.
func (c container) recreateVolume(ctx context.Context) error {
	if err := c.compose(ctx, nil, "rm", "--stop", "--force", c.service.Name); err != nil {
		return err
	}
	if err := docker.NewClient().RemoveVolume(ctx, c.service.ConfigVolume()); err != nil {
		return err
	}
	return c.compose(ctx, nil, "create", c.service.Name)
}
