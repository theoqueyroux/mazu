package media

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const disksByUUID = "/dev/disk/by-uuid"

// location names a directory by the UUID of its filesystem and its path in there. An empty mount
// point differs in one or the other from the directory that belongs there, also on Btrfs, where
// two mounts can share a filesystem. It is "" where no disk with a UUID tells, as on NFS.
func location(directory *os.File) (string, error) {
	path, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", directory.Fd()))
	if err != nil {
		return "", err
	}
	id, err := mountID(directory)
	if err != nil {
		return "", err
	}
	mount, err := findMount(id)
	if err != nil {
		return "", err
	}
	uuid, err := diskUUID(mount.source)
	if err != nil || uuid == "" {
		return "", err
	}
	inside, err := filepath.Rel(mount.point, path)
	if err != nil {
		return "", err
	}
	return uuid + ":" + filepath.Join(mount.root, inside), nil
}

// mountID asks for the open file itself, so that no later mount can change the answer.
func mountID(file *os.File) (string, error) {
	path := fmt.Sprintf("/proc/self/fdinfo/%d", file.Fd())
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(content)) {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			return strings.TrimSpace(id), nil
		}
	}
	return "", fmt.Errorf("%s has no mnt_id", path)
}

// mount is one line of mountinfo. Its root is the directory of the filesystem that is at point.
type mount struct{ root, point, source string }

func findMount(id string) (mount, error) {
	file, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return mount{}, err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		before, after, _ := strings.Cut(lines.Text(), " - ")
		place, origin := strings.Fields(before), strings.Fields(after)
		if len(place) > 4 && len(origin) > 1 && place[0] == id {
			return mount{
				root: unescape.Replace(place[3]), point: unescape.Replace(place[4]),
				source: unescape.Replace(origin[1]),
			}, nil
		}
	}
	return mount{}, errors.Join(fmt.Errorf("no mount has the ID %s", id), lines.Err())
}

// diskUUID returns "" for a source that is no disk or has no UUID.
func diskUUID(source string) (string, error) {
	device, err := filepath.EvalSymlinks(source)
	if err != nil || !filepath.IsAbs(source) {
		return "", nil
	}
	links, err := os.ReadDir(disksByUUID)
	if err != nil {
		return "", nil
	}
	for _, link := range links {
		target, err := filepath.EvalSymlinks(filepath.Join(disksByUUID, link.Name()))
		if err == nil && target == device {
			return link.Name(), nil
		}
	}
	return "", nil
}

// Location returns what Restore compares later, or "" if it could not tell anything.
func Location(path string) (string, error) {
	directory, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer directory.Close()
	return location(directory)
}

func rootLocation(root *os.Root) (string, error) {
	directory, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer directory.Close()
	return location(directory)
}

// Restore puts the marker back into a directory that was emptied or made again. It refuses unless
// path is in the same place of the same filesystem as before, so an empty mount point stays empty.
func Restore(path, id, expected string) error {
	root, err := os.OpenRoot(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist; if its disk is mounted, run:\n  mkdir '%s'\n"+
			"then run `pira install` again", path, path)
	}
	if err != nil {
		return err
	}
	defer root.Close()
	found, err := rootLocation(root)
	if err != nil {
		return err
	}
	if expected == "" || found == "" {
		return explainUnknown(path, id)
	}
	if found != expected {
		return fmt.Errorf("%s is not on the disk that pira was installed with; "+
			"mount the right one there and run `pira install` again", path)
	}
	// Written below the open directory, whatever is mounted on path by now.
	file, err := root.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, id)
	return errors.Join(err, file.Sync(), file.Close())
}

// explainUnknown leaves it to the user to say that this is the right disk.
func explainUnknown(path, id string) error {
	return fmt.Errorf("%s has no %s file and pira cannot tell on which disk it is, so it may be "+
		"an empty mount point; if it is the right disk and you emptied the directory, run:\n"+
		"  printf %s > '%s'\nthen run `pira install` again",
		path, marker, id, filepath.Join(path, marker))
}
