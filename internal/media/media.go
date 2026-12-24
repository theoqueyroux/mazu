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

// Directories below the media path. Imports hardlink from the first to the second.
var directories = []string{
	"downloads",
	"downloads/radarr",
	"downloads/sonarr",
	"library",
	"library/movies",
	"library/series",
}

// directoryMode lets Jellyfin read, which runs as another user than the owner.
const directoryMode = 0o755

// libraries each get a marker too, because Jellyfin does not watch a folder that is empty when
// it starts: the first film would stay invisible until the next start.
var libraries = []string{"library/movies", "library/series"}

// Prepare checks path and creates mazu's directories in it. It never creates path, and returns
// the ID that CheckMounted expects there.
func Prepare(path string) (id string, err error) {
	if err := check(path); err != nil {
		return "", err
	}
	if err := createDirectories(path); err != nil {
		return "", err
	}
	if err := checkDirectories(path); err != nil {
		return "", err
	}
	if err := checkReadable(path); err != nil {
		return "", err
	}
	if err := checkSameFilesystem(path); err != nil {
		return "", err
	}
	for _, name := range libraries {
		if err := createMarker(filepath.Join(path, name), nil); err != nil {
			return "", err
		}
	}
	if err := createMarker(path, []byte(rand.Text())); err != nil {
		return "", err
	}
	return readID(path)
}

// checkPath reports a path that cannot work, or whose disk in fstab is not mounted.
func checkPath(path string) error {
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
	return nil
}

func check(path string) error {
	if err := checkPath(path); err != nil {
		return err
	}
	account, err := user.Current()
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist; create it with:\n  %s", path, createCommand(path))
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
	probe := filepath.Join(path, ".mazu-check-"+rand.Text())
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
	for _, name := range directories {
		other, err := device(filepath.Join(path, name))
		if err != nil {
			return err
		}
		if other != downloads {
			return fmt.Errorf("downloads and %s in %s are on different filesystems, "+
				"so imports cannot be hardlinks; use one filesystem for both", name, path)
		}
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

// checkDirectories refuses links, which a hijacked service could make to have Docker mount
// another directory of the user the next time.
func checkDirectories(path string) error {
	for _, name := range directories {
		if err := checkDirectory(filepath.Join(path, name)); err != nil {
			return err
		}
	}
	return nil
}

func checkDirectory(directory string) error {
	info, err := os.Lstat(directory)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory, not a link or a file", directory)
	}
	return nil
}

// createDirectories gives the new ones the same mode whatever the umask of the shell is. It checks
// each one that exists first, or it would create the next ones where a link leads.
func createDirectories(path string) error {
	for _, name := range directories {
		directory := filepath.Join(path, name)
		err := os.Mkdir(directory, directoryMode)
		if errors.Is(err, fs.ErrExist) {
			if err := checkDirectory(directory); err != nil {
				return err
			}
			continue
		}
		if err := errors.Join(err, os.Chmod(directory, directoryMode)); err != nil {
			return err
		}
	}
	return nil
}

// checkReadable finds directories that existed before and keep Jellyfin out, which runs as
// another user than their owner. Only the user may decide to open them.
func checkReadable(path string) error {
	var closed []string
	for _, name := range append([]string{"library"}, libraries...) {
		directory := filepath.Join(path, name)
		info, err := os.Stat(directory)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o005 != 0o005 {
			closed = append(closed, "'"+directory+"'")
		}
	}
	if len(closed) == 0 {
		return nil
	}
	return fmt.Errorf("the library is closed to Jellyfin, which runs as a separate user; run:\n"+
		"  chmod o+rx %s\nthen run the install again", strings.Join(closed, " "))
}
