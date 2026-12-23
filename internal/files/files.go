// Package files writes and removes the files pira owns.
package files

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Write replaces path atomically, also when the machine loses power, and leaves its content
// alone when it already matches.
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
	if err := create(temporary, content, mode); err != nil {
		return err
	}
	return Rename(temporary, path)
}

// create gives the file its mode whatever the umask is, since containers read some of them.
func create(path string, content []byte, mode fs.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Chmod(mode), file.Sync(), file.Close())
}

// Rename moves a file or directory and returns once the disk has the new name.
func Rename(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(to))
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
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
