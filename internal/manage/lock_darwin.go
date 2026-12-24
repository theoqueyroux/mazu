package manage

import (
	"os"
	"path/filepath"
)

// lockPath does not use the temporary folder of the user, where macOS deletes old files.
func lockPath(name string) (string, error) {
	paths, err := newPaths()
	if err != nil {
		return "", err
	}
	folder := filepath.Join(paths.data, "locks")
	return filepath.Join(folder, name), os.MkdirAll(folder, 0o755)
}
