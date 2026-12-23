// Package files writes and removes the files projpira owns.
package files

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Write replaces path atomically, and leaves its content alone when it already matches.
func Write(path string, content []byte, mode fs.FileMode) error {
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

// Remove deletes files and ignores those that do not exist.
func Remove(paths ...string) error {
	var failures []error
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove: %w", err))
		}
	}
	return errors.Join(failures...)
}
