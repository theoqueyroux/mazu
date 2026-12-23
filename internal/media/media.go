// Package media prepares and guards the directory where videos are stored.
package media

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
)

// Marker is the file that proves the media disk is mounted: an empty mount point lacks it.
const Marker = ".projpira"

// Directories below the media path. Imports hardlink from the first to the second.
var directories = []string{
	"downloads",
	"downloads/radarr",
	"downloads/sonarr",
	"library",
	"library/movies",
	"library/series",
}

// libraries each get a marker too, because Jellyfin does not watch a folder that is empty when
// it starts: the first film would stay invisible until the next start.
var libraries = []string{"library/movies", "library/series"}

// Prepare checks path and creates projpira's directories in it. It never creates path.
func Prepare(path string) error {
	if err := check(path); err != nil {
		return err
	}
	for _, name := range directories {
		err := os.Mkdir(filepath.Join(path, name), 0o755)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if err := checkSameFilesystem(path); err != nil {
		return err
	}
	for _, name := range libraries {
		if err := os.WriteFile(filepath.Join(path, name, Marker), nil, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(path, Marker), nil, 0o644)
}

// CheckMounted reports an error unless path is the directory that Prepare set up.
func CheckMounted(path string) error {
	if _, err := os.Stat(filepath.Join(path, Marker)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	point, err := configuredPoint(path)
	if err != nil {
		return err
	}
	if point == "" || point == "/" {
		point = path
	}
	return fmt.Errorf("%s is not mounted, %s is missing there; run:\n  sudo mount %s",
		path, Marker, point)
}

func check(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("the media path must be absolute, got %q", path)
	}
	if strings.ContainsAny(path, "'\\\n") {
		return fmt.Errorf("the media path %q contains a quote, backslash or line break", path)
	}
	unmounted, err := unmountedPoint(path)
	if err != nil {
		return err
	}
	if unmounted != "" {
		return fmt.Errorf("the disk for %s is not mounted; run:\n  sudo mount %s", path, unmounted)
	}
	account, err := user.Current()
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist; create it with:\n"+
			"  sudo install -d -o %s -g %s %s", path, account.Uid, account.Gid, path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	return checkFilesystem(path, account)
}

// checkFilesystem tries what imports rely on with files of its own, then removes them.
func checkFilesystem(path string, account *user.User) (err error) {
	probe := filepath.Join(path, ".projpira-check-"+rand.Text())
	if err := os.Mkdir(probe, 0o700); err != nil {
		return fmt.Errorf("%s is not writable (%w); run:\n  sudo chown %s:%s %s",
			path, err, account.Uid, account.Gid, path)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(probe)) }()

	original := filepath.Join(probe, "original")
	if err := os.WriteFile(original, nil, 0o600); err != nil {
		return err
	}
	if err := checkOwnership(original); err != nil {
		return unsupported(path, "Unix ownership and permissions", err)
	}
	if err := os.Link(original, filepath.Join(probe, "link")); err != nil {
		return unsupported(path, "hardlinks", err)
	}
	return nil
}

func checkOwnership(file string) error {
	for _, mode := range []fs.FileMode{0o600, 0o640} {
		if err := os.Chmod(file, mode); err != nil {
			return err
		}
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		if info.Mode().Perm() != mode {
			return fmt.Errorf("mode stays %v after setting %v", info.Mode().Perm(), mode)
		}
		if owner := info.Sys().(*syscall.Stat_t).Uid; int(owner) != os.Getuid() {
			return fmt.Errorf("new files belong to UID %d", owner)
		}
	}
	return nil
}

func unsupported(path, feature string, cause error) error {
	return fmt.Errorf("the filesystem of %s does not support %s (%w); "+
		"choose a directory on ext4, XFS or Btrfs, or mount this one without uid, gid and "+
		"umask options; to see how it is mounted, run:\n  findmnt --target %s",
		path, feature, cause, path)
}

func checkSameFilesystem(path string) error {
	downloads, err := device(filepath.Join(path, "downloads"))
	if err != nil {
		return err
	}
	library, err := device(filepath.Join(path, "library"))
	if err != nil {
		return err
	}
	if downloads != library {
		return fmt.Errorf("downloads and library in %s are on different filesystems, "+
			"so imports cannot be hardlinks; use one filesystem for both", path)
	}
	return nil
}

func device(path string) (uint64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Sys().(*syscall.Stat_t).Dev, nil
}
