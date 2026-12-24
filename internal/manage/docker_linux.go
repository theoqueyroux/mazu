package manage

import (
	"context"
	"fmt"
	"strings"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// ReleaseDocker stops the daemon unless it runs containers mazu did not create.
// It leaves the daemon alone when that cannot be determined.
func (m *Manager) ReleaseDocker(ctx context.Context) error {
	foreign, err := docker.NewClient().ForeignContainers(ctx, stack.Project)
	if err != nil {
		return fmt.Errorf("leave Docker running: %w", err)
	}
	if len(foreign) > 0 {
		names := strings.Join(foreign, " ")
		_, err := fmt.Fprintln(m.out, "Docker keeps running for other containers:", names)
		return err
	}
	// Docker's unit allows few starts per minute, which on-demand use would exhaust.
	if err := systemd.Run(ctx, "reset-failed", "docker.service"); err != nil {
		return err
	}
	// Waiting here would deadlock: systemd stops docker.service after the caller's unit.
	// It fails if a service asked for the daemon meanwhile, whose start it would cancel.
	return systemd.Run(ctx, "stop", "--no-block", "--job-mode=fail", "docker.service")
}
