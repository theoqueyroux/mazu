package manage

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// paths locates everything projpira writes. The systemd user manager does not see the
// XDG variables of a login shell, so these are the defaults rather than their values.
type paths struct {
	binary string
	data   string
	units  string
}

func newPaths() (paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return paths{}, err
	}
	return paths{
		binary: filepath.Join(home, ".local/bin/projpira"),
		data:   filepath.Join(home, ".local/share/projpira"),
		units:  filepath.Join(home, ".config/systemd/user"),
	}, nil
}

func (p paths) compose() string { return filepath.Join(p.data, "compose.yaml") }

// writeFile replaces path atomically, and leaves it alone when it already matches.
func writeFile(path string, content []byte, mode fs.FileMode) error {
	current, err := os.ReadFile(path)
	if err == nil && bytes.Equal(current, content) {
		return os.Chmod(path, mode)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary := path + ".new"
	if err := os.WriteFile(temporary, content, mode); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func removeFiles(files ...string) error {
	var failures []error
	for _, path := range files {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove: %w", err))
		}
	}
	return errors.Join(failures...)
}
