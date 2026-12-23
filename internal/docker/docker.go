// Package docker talks to the rootless Docker daemon of the current user.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
)

const composeProjectLabel = "com.docker.compose.project"

// Socket is the path of the rootless daemon's API socket. It is never the rootful one.
func Socket() string { return fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid()) }

// Host is Socket in the form that DOCKER_HOST expects.
func Host() string { return "unix://" + Socket() }

// Client calls the Docker Engine API.
type Client struct{ http http.Client }

// NewClient returns a client for the daemon behind Socket.
func NewClient() *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", Socket())
	}
	return &Client{http: http.Client{Transport: &http.Transport{DialContext: dial}}}
}

// IsRootless reports whether the daemon really runs in rootless mode.
func (c *Client) IsRootless(ctx context.Context) (bool, error) {
	var info struct{ SecurityOptions []string }
	if err := c.get(ctx, "/info", &info); err != nil {
		return false, err
	}
	return slices.Contains(info.SecurityOptions, "name=rootless"), nil
}

// ForeignContainers names the running containers that do not belong to project.
func (c *Client) ForeignContainers(ctx context.Context, project string) ([]string, error) {
	var containers []struct {
		Names  []string
		Labels map[string]string
	}
	if err := c.get(ctx, "/containers/json", &containers); err != nil {
		return nil, err
	}
	var foreign []string
	for _, container := range containers {
		if container.Labels[composeProjectLabel] != project {
			foreign = append(foreign, strings.Join(container.Names, ","))
		}
	}
	return foreign, nil
}

func (c *Client) get(ctx context.Context, path string, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("query rootless Docker: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("query rootless Docker: %s returned %s", path, response.Status)
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("query rootless Docker: decode %s: %w", path, err)
	}
	return nil
}
