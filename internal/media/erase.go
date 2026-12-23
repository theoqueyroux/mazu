package media

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// videoDirectories hold every download and every video, and nothing else in the media path does.
var videoDirectories = []string{"downloads", "library"}

// Videos describes what EraseVideos deletes.
type Videos struct {
	Directories []string
	Files       int
	Bytes       int64
}

// FindVideos measures what is there, or says why it must not be deleted.
func FindVideos(path, id, expected string) (Videos, error) {
	root, err := openErasable(path, id, expected)
	if err != nil {
		return Videos{}, err
	}
	defer root.Close()
	var found Videos
	for _, name := range videoDirectories {
		if err := found.add(root, name); err != nil {
			return Videos{}, err
		}
	}
	return found, nil
}

// add counts a file once however many names it has, as an import leaves it two.
func (v *Videos) add(root *os.Root, directory string) error {
	info, err := root.Lstat(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(root.Name(), directory)
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory, not a link or a file", path)
	}
	v.Directories = append(v.Directories, path)
	return fs.WalkDir(root.FS(), directory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || entry.Name() == marker {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		v.Files++
		v.Bytes += info.Size() / int64(info.Sys().(*syscall.Stat_t).Nlink)
		return nil
	})
}

// EraseVideos deletes every download and video. It never follows a link, leaves everything else
// in path alone and refuses where another filesystem is mounted inside.
func EraseVideos(path, id, expected string) error {
	root, err := openErasable(path, id, expected)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range videoDirectories {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

// openErasable returns the directory that has the marker with id and is at the expected location,
// because a copy of the disk has the marker too. What happens to path later,
// such as another disk in its place, does not change which directory that is.
func openErasable(path, id, expected string) (*os.Root, error) {
	root, err := openDisk(path, id)
	if err != nil {
		return nil, err
	}
	if err := checkLocation(root, expected); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	for _, name := range videoDirectories {
		if err := CheckNoMounts(filepath.Join(path, name)); err != nil {
			return nil, errors.Join(err, root.Close())
		}
	}
	return root, nil
}

func checkLocation(root *os.Root, expected string) error {
	found, err := rootLocation(root)
	if err != nil {
		return err
	}
	if expected != "" && found != expected {
		return fmt.Errorf("%s is not on the disk that pira was installed with, so nothing was "+
			"deleted; mount the right one there", root.Name())
	}
	return nil
}

func openDisk(path, id string) (*os.Root, error) {
	root, err := os.OpenRoot(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, CheckDisk(path, id)
	}
	if err != nil {
		return nil, err
	}
	if err := errors.Join(CheckDisk(path, id), checkSame(root, path)); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return root, nil
}

func checkSame(root *os.Root, path string) error {
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return fmt.Errorf("%s was replaced just now; try again", path)
	}
	return nil
}

// CheckNoMounts reports an error if a filesystem is mounted on directory or below it, because
// deleting directory would empty that one too.
func CheckNoMounts(directory string) error {
	resolved, err := filepath.EvalSymlinks(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	points, err := mountPoints("/proc/self/mountinfo", 4)
	if err != nil {
		return err
	}
	for _, point := range points {
		if contains(resolved, point) {
			return fmt.Errorf("another filesystem is mounted on %s, so nothing was deleted; "+
				"unmount it first", point)
		}
	}
	return nil
}

// RemoveTraces deletes the markers and those directories of Prepare that are empty.
func RemoveTraces(path, id string) error {
	root, err := openDisk(path, id)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range libraries {
		if err := removeEmpty(root, filepath.Join(name, marker)); err != nil {
			return err
		}
	}
	for _, name := range slices.Backward(directories) {
		if err := removeEmpty(root, name); err != nil {
			return err
		}
	}
	return root.Remove(marker)
}

// removeEmpty leaves links, whatever has content and files that are no markers.
func removeEmpty(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() && (!info.Mode().IsRegular() || info.Size() > 0 || info.Name() != marker) {
		return nil
	}
	err = root.Remove(name)
	if errors.Is(err, syscall.ENOTEMPTY) {
		return nil
	}
	return err
}
