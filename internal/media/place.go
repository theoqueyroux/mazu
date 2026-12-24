package media

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Place is where a media directory is, or would be if it does not exist yet. It keeps the deepest
// directory open that does, so that no later mount changes where mazu writes.
type Place struct {
	// Location is what the function Location returns once the directory exists.
	Location string
	// Source is the disk, and Point where it is mounted.
	Source, Point string

	path string
	root *os.Root
	// missing is the part of path that does not exist, or "".
	missing string
}

// Find looks at path without changing anything. The caller closes the result.
func Find(path string) (*Place, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	existing, missing := path, ""
	root, err := os.OpenRoot(existing)
	for errors.Is(err, fs.ErrNotExist) && existing != "/" {
		missing = filepath.Join(filepath.Base(existing), missing)
		existing = filepath.Dir(existing)
		root, err = os.OpenRoot(existing)
	}
	if err != nil {
		return nil, err
	}
	found, disk, err := locate(root)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	if found != "" {
		found = filepath.Join(found, missing)
	}
	return &Place{
		Location: found, Source: disk.source, Point: disk.point,
		path: path, root: root, missing: missing,
	}, nil
}

// Close ends the use of the place.
func (p *Place) Close() error { return p.root.Close() }

// Missing reports whether the directory does not exist.
func (p *Place) Missing() bool { return p.missing != "" }

// diskFolders is where disks are mounted by custom.
var diskFolders = []string{"/mnt", "/media", "/run/media"}

// LooksUnmounted reports whether path is where disks are mounted, but on none of them, and has
// nothing in it. fstab does not list a disk that is mounted by hand, so only this tells.
func (p *Place) LooksUnmounted() (bool, error) {
	onDisk := func(folder string) bool { return contains(folder, p.Point) }
	belongs := func(folder string) bool { return contains(folder, p.path) }
	if !slices.ContainsFunc(diskFolders, belongs) || slices.ContainsFunc(diskFolders, onDisk) {
		return false, nil
	}
	if p.Missing() {
		return true, nil
	}
	directory, err := p.root.Open(".")
	if err != nil {
		return false, err
	}
	defer directory.Close()
	_, err = directory.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return false, err
}

// Create makes the directory if it is missing.
func (p *Place) Create() error {
	if !p.Missing() {
		return nil
	}
	err := p.root.MkdirAll(p.missing, directoryMode)
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("only root can create %s; run:\n  %s\nthen run the install again",
			p.path, createCommand(p.path))
	}
	return err
}

// Restore puts the marker back into a directory that was emptied or made again.
func (p *Place) Restore(id string) error {
	name := filepath.Join(p.missing, marker)
	file, err := p.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, id)
	return errors.Join(err, file.Sync(), file.Close())
}

func createCommand(path string) string {
	return fmt.Sprintf("sudo install -d -o %d -g %d '%s'", os.Getuid(), os.Getgid(), path)
}
