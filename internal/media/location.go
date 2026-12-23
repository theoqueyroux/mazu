package media

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const disksByUUID = "/dev/disk/by-uuid"

// location names a directory by the UUID of its filesystem and its path in there. An empty mount
// point differs in one or the other from the directory that belongs there, also on Btrfs, where
// two mounts can share a filesystem. It is "" where no disk with a UUID tells, as on NFS.
func location(directory *os.File) (string, mount, error) {
	path, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", directory.Fd()))
	if err != nil {
		return "", mount{}, err
	}
	id, err := mountID(directory)
	if err != nil {
		return "", mount{}, err
	}
	found, err := findMount(id)
	if err != nil {
		return "", mount{}, err
	}
	uuid, err := diskUUID(found.source)
	if err != nil || uuid == "" {
		return "", found, err
	}
	inside, err := filepath.Rel(found.point, path)
	if err != nil {
		return "", mount{}, err
	}
	return uuid + ":" + filepath.Join(found.root, inside), found, nil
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

// Location returns what tells the directory path from any other later, or "" if nothing does.
func Location(path string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return rootLocation(root)
}

func rootLocation(root *os.Root) (string, error) {
	found, _, err := locate(root)
	return found, err
}

func locate(root *os.Root) (string, mount, error) {
	directory, err := root.Open(".")
	if err != nil {
		return "", mount{}, err
	}
	defer directory.Close()
	return location(directory)
}
