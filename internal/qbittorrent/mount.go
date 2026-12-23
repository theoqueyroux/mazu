package qbittorrent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

type object = map[string]any

// MountSpec returns the CDI file that gives the container the downloads folder of media.
// Docker reads it at every start, and starts nothing while the folder is missing. The Compose
// file asks for the mount by its kind and name.
func MountSpec(media string) ([]byte, error) {
	if !filepath.IsAbs(media) {
		return nil, fmt.Errorf("media folder %q: use an absolute path", media)
	}
	mount := object{
		"hostPath":      filepath.Join(media, "downloads"),
		"containerPath": downloads,
		// Docker appends "ro" to these because the root filesystem is read-only; "rrw" wins.
		"options": []string{"bind", "rrw", "noexec", "nosuid", "nodev"},
	}
	device := object{"name": "downloads", "containerEdits": object{"mounts": []object{mount}}}
	return json.Marshal(object{
		"cdiVersion": "0.6.0",
		"kind":       "projpira/media",
		"devices":    []object{device},
	})
}
