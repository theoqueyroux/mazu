// Package docker talks to the Docker daemon of the current user: a rootless one on Linux, Docker
// Desktop on macOS.
package docker

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/api"
)

const (
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
)

// Host is Socket in the form that DOCKER_HOST expects.
func Host() string { return "unix://" + Socket() }

// Client calls the Docker Engine API.
type Client struct{ api api.Client }

// NewClient returns a client for the daemon behind Socket.
func NewClient() *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", Socket())
	}
	// Every client has connections of its own, which would stay open in the agent on macOS.
	transport := &http.Transport{DialContext: dial, IdleConnTimeout: time.Second}
	return &Client{api.Client{BaseURL: "http://docker", HTTP: http.Client{Transport: transport}}}
}

// ProjectFilter selects what belongs to a Compose project in a command of the Docker CLI.
func ProjectFilter(project string) string { return "label=" + composeProjectLabel + "=" + project }

// Ping reports an error unless the daemon answers.
func (c *Client) Ping(ctx context.Context) error {
	if err := c.api.Do(ctx, http.MethodGet, "/_ping", nil, nil); err != nil {
		return fmt.Errorf("reach Docker: %w", err)
	}
	return nil
}

// IsRootless reports whether the daemon really runs in rootless mode.
func (c *Client) IsRootless(ctx context.Context) (bool, error) {
	var info struct{ SecurityOptions []string }
	if err := c.api.Get(ctx, "/info", &info); err != nil {
		return false, fmt.Errorf("query rootless Docker: %w", err)
	}
	return slices.Contains(info.SecurityOptions, "name=rootless"), nil
}

// ForeignContainers names the running containers that do not belong to project.
func (c *Client) ForeignContainers(ctx context.Context, project string) ([]string, error) {
	var containers []struct {
		Names  []string
		Labels map[string]string
	}
	if err := c.api.Get(ctx, "/containers/json", &containers); err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	var foreign []string
	for _, container := range containers {
		if container.Labels[composeProjectLabel] != project {
			foreign = append(foreign, strings.Join(container.Names, ","))
		}
	}
	return foreign, nil
}
