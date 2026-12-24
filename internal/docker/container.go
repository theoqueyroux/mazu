package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const composeHashLabel = "com.docker.compose.config-hash"

// Container is the container of a Compose service, running or not.
type Container struct {
	ID     string
	State  string
	Labels map[string]string
}

// Running reports whether the container's process exists.
func (c Container) Running() bool { return c.State == "running" }

// ConfigHash is Compose's hash of the definition that the container was created from.
func (c Container) ConfigHash() string { return c.Labels[composeHashLabel] }

// Containers returns the container of a Compose service, or none before its first start.
func (c *Client) Containers(ctx context.Context, project, service string) ([]Container, error) {
	filter, err := json.Marshal(map[string][]string{"label": {
		composeProjectLabel + "=" + project,
		composeServiceLabel + "=" + service,
	}})
	if err != nil {
		return nil, err
	}
	var containers []Container
	query := url.Values{"all": {"true"}, "filters": {string(filter)}}
	if err := c.api.Get(ctx, "/containers/json?"+query.Encode(), &containers); err != nil {
		return nil, fmt.Errorf("find the %s container: %w", service, err)
	}
	return containers, nil
}

// ErrNoContainer means that a service does not have exactly one container.
var ErrNoContainer = errors.New("no single container")

// WaitForExit blocks until the container of a Compose service exits and returns its code.
func (c *Client) WaitForExit(ctx context.Context, project, service string) (int, error) {
	containers, err := c.Containers(ctx, project, service)
	if err != nil {
		return 0, err
	}
	if len(containers) != 1 {
		return 0, fmt.Errorf("%w: found %d for %s", ErrNoContainer, len(containers), service)
	}
	var exit struct{ StatusCode int }
	path := "/containers/" + containers[0].ID + "/wait"
	if err := c.api.Do(ctx, http.MethodPost, path, nil, &exit); err != nil {
		return 0, fmt.Errorf("wait for the %s container: %w", service, err)
	}
	return exit.StatusCode, nil
}

const healthInterval = 50 * time.Millisecond

// WaitUntilHealthy blocks until the health check of the container of a Compose service passes, or
// fails for good. Compose can wait too, but it looks only twice a second.
func (c *Client) WaitUntilHealthy(ctx context.Context, project, service string) error {
	containers, err := c.Containers(ctx, project, service)
	if err != nil {
		return err
	}
	if len(containers) != 1 {
		return fmt.Errorf("%w: found %d for %s", ErrNoContainer, len(containers), service)
	}
	for {
		var container struct {
			State struct {
				Status   string
				ExitCode int
				Health   struct{ Status string }
			}
		}
		path := "/containers/" + containers[0].ID + "/json"
		if err := c.api.Get(ctx, path, &container); err != nil {
			return fmt.Errorf("look at the %s container: %w", service, err)
		}
		state := container.State
		switch {
		case state.Status != "running":
			return fmt.Errorf("%s is %s with code %d", service, state.Status, state.ExitCode)
		case state.Health.Status == "healthy":
			return nil
		case state.Health.Status == "unhealthy":
			return fmt.Errorf("%s started, but does not answer", service)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s does not answer yet: %w", service, ctx.Err())
		case <-time.After(healthInterval):
		}
	}
}
