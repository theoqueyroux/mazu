// Package docker talks to the rootless Docker daemon of the current user.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/theoqueyroux/projpira/internal/api"
)

const (
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
)

// Socket is the path of the rootless daemon's API socket. It is never the rootful one.
func Socket() string { return fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid()) }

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
	transport := &http.Transport{DialContext: dial}
	return &Client{api.Client{BaseURL: "http://docker", HTTP: http.Client{Transport: transport}}}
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

// WaitForExit blocks until the container of a Compose service exits and returns its code.
func (c *Client) WaitForExit(ctx context.Context, project, service string) (int, error) {
	filter, err := json.Marshal(map[string][]string{"label": {
		composeProjectLabel + "=" + project,
		composeServiceLabel + "=" + service,
	}})
	if err != nil {
		return 0, err
	}
	var containers []struct{ ID string }
	query := url.Values{"all": {"true"}, "filters": {string(filter)}}
	if err := c.api.Get(ctx, "/containers/json?"+query.Encode(), &containers); err != nil {
		return 0, fmt.Errorf("find the %s container: %w", service, err)
	}
	if len(containers) != 1 {
		return 0, fmt.Errorf("found %d %s containers, want 1", len(containers), service)
	}
	var exit struct{ StatusCode int }
	path := "/containers/" + containers[0].ID + "/wait"
	if err := c.api.Do(ctx, http.MethodPost, path, nil, &exit); err != nil {
		return 0, fmt.Errorf("wait for the %s container: %w", service, err)
	}
	return exit.StatusCode, nil
}

// Extract unpacks a tar archive into directory of a container unless marker exists there.
func (c *Client) Extract(
	ctx context.Context, container, directory, marker string, archive []byte,
) error {
	path := "/containers/" + container + "/archive?path=" + url.QueryEscape(directory)
	exists := "/containers/" + container + "/archive?path=" + url.QueryEscape(marker)
	err := c.api.Do(ctx, http.MethodHead, exists, nil, nil)
	if err == nil {
		return nil
	}
	if missing, ok := errors.AsType[*api.StatusError](err); !ok || missing.Code != 404 {
		return fmt.Errorf("look for %s in %s: %w", marker, container, err)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPut, c.api.BaseURL+path, bytes.NewReader(archive))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-tar")
	response, err := c.api.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("copy files into %s: %w", container, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("copy files into %s: %s", container, response.Status)
	}
	return nil
}
