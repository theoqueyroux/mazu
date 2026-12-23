package docker

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/theoqueyroux/projpira/internal/api"
)

// VolumeSize returns how many bytes the files in a volume take.
func (c *Client) VolumeSize(ctx context.Context, name string) (uint64, error) {
	var usage struct {
		Volumes []struct {
			Name      string
			UsageData struct{ Size int64 }
		}
	}
	if err := c.api.Get(ctx, "/system/df?type=volume", &usage); err != nil {
		return 0, fmt.Errorf("measure the volume %s: %w", name, err)
	}
	for _, volume := range usage.Volumes {
		if volume.Name == name && volume.UsageData.Size >= 0 {
			return uint64(volume.UsageData.Size), nil
		}
	}
	return 0, fmt.Errorf("the size of the volume %s is unknown to Docker", name)
}

// RemoveVolume deletes a volume and everything in it, if it exists.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	err := c.api.Do(ctx, http.MethodDelete, "/volumes/"+name, nil, nil)
	if err != nil && !hasStatus(err, http.StatusNotFound) {
		return fmt.Errorf("remove the volume %s: %w", name, err)
	}
	return nil
}

// RemoveImage deletes an image unless it is gone already or a container uses it.
func (c *Client) RemoveImage(ctx context.Context, name string) error {
	err := c.api.Do(ctx, http.MethodDelete, "/images/"+name, nil, nil)
	if err == nil || hasStatus(err, http.StatusNotFound) || hasStatus(err, http.StatusConflict) {
		return nil
	}
	return fmt.Errorf("remove the old image %s: %w", name, err)
}

func hasStatus(err error, code int) bool {
	status, ok := errors.AsType[*api.StatusError](err)
	return ok && status.Code == code
}
