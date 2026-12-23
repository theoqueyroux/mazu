package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Extract unpacks a tar archive into directory of a container unless marker exists there.
func (c *Client) Extract(
	ctx context.Context, container, directory, marker string, archive io.Reader,
) error {
	err := c.api.Do(ctx, http.MethodHead, archivePath(container, marker), nil, nil)
	if err == nil {
		return nil
	}
	if !hasStatus(err, http.StatusNotFound) {
		return fmt.Errorf("look for %s in %s: %w", marker, container, err)
	}
	return c.WriteArchive(ctx, container, directory, archive)
}

// ReadArchive writes everything in directory of a container to archive, as a tar archive with
// the owners that the container sees.
func (c *Client) ReadArchive(
	ctx context.Context, container, directory string, archive io.Writer,
) error {
	response, err := c.transfer(ctx, http.MethodGet, container, directory+"/.", nil)
	if err != nil {
		return fmt.Errorf("copy files from %s: %w", container, err)
	}
	_, err = io.Copy(archive, response.Body)
	if err := errors.Join(err, response.Body.Close()); err != nil {
		return fmt.Errorf("copy files from %s: %w", container, err)
	}
	return nil
}

// WriteArchive unpacks a tar archive into directory of a container and keeps its owners.
func (c *Client) WriteArchive(
	ctx context.Context, container, directory string, archive io.Reader,
) error {
	response, err := c.transfer(ctx, http.MethodPut, container, directory, archive)
	if err != nil {
		return fmt.Errorf("copy files into %s: %w", container, err)
	}
	return response.Body.Close()
}

func archivePath(container, path string) string {
	return "/containers/" + container + "/archive?path=" + url.QueryEscape(path)
}

func (c *Client) transfer(
	ctx context.Context, method, container, path string, archive io.Reader,
) (*http.Response, error) {
	request, err := http.NewRequestWithContext(
		ctx, method, c.api.BaseURL+archivePath(container, path), archive)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-tar")
	response, err := c.api.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, errors.New(response.Status)
	}
	return response, nil
}
