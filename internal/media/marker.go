package media

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

// marker is the file that proves the media disk is mounted: an empty mount point lacks it,
// and another disk has another ID in it.
const marker = ".pira"

var validID = regexp.MustCompile(`^[A-Z2-7]{26}$`)

// ErrNoMarker means that nothing in fstab is unmounted and still the marker is missing.
var ErrNoMarker = errors.New("has no " + marker + " file, so it may not be the media disk")

// CheckMounted reports an error unless path is on the disk where Prepare returned id and has
// its directories.
func CheckMounted(path, id string) error {
	if err := CheckDisk(path, id); err != nil {
		return err
	}
	return checkDirectories(path)
}

// CheckDisk reports an error unless path is the directory where Prepare returned id.
func CheckDisk(path, id string) error {
	found, err := readID(path)
	if err == nil && found == id {
		return nil
	}
	if err == nil {
		return fmt.Errorf("%s is on another disk than the one pira was installed with; "+
			"mount the right one there", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	unmounted, err := unmountedPoint(path)
	if err != nil {
		return err
	}
	if unmounted != "" {
		return fmt.Errorf("%s is not mounted, %s is missing there; run:\n  sudo mount %s",
			path, marker, unmounted)
	}
	return fmt.Errorf("%s %w; if you emptied it, run `pira install`", path, ErrNoMarker)
}

// createMarker leaves a file that exists alone, whatever it is.
func createMarker(directory string, content []byte) error {
	path := filepath.Join(directory, marker)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Sync(), file.Close())
}

func readID(directory string) (string, error) {
	path := filepath.Join(directory, marker)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	content := make([]byte, 64)
	count, err := file.Read(content)
	if err != nil || !validID.Match(content[:count]) {
		return "", fmt.Errorf("%s is not a file that pira made; move it somewhere else", path)
	}
	return string(content[:count]), nil
}

// Resolve follows the links in path as far as it exists, because mount tables have none.
func Resolve(path string) string {
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path || !filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(Resolve(parent), filepath.Base(path))
}

// CheckOutside reports an error if path and private, where pira keeps its own files, contain
// one another: pira deletes old files in private, and services can read all of path.
func CheckOutside(path, private string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // Prepare explains it.
	}
	if err != nil {
		return err
	}
	private = Resolve(private)
	if contains(resolved, private) || contains(private, resolved) {
		return fmt.Errorf("%s overlaps with %s, where pira keeps its own files; "+
			"choose another directory for videos", path, private)
	}
	return nil
}
