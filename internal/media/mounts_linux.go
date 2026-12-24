package media

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// unescape decodes the octal escapes of fstab and mountinfo.
var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// unmountedPoint returns the mount point in fstab that should hold path but is not mounted,
// or "" if there is none.
func unmountedPoint(path string) (string, error) {
	point, err := configuredPoint(path)
	if err != nil || point == "" {
		return "", err
	}
	mounted, err := allPoints()
	if err != nil {
		return "", err
	}
	if slices.Contains(mounted, point) {
		return "", nil
	}
	return point, nil
}

// configuredPoint returns the deepest fstab mount point that contains path, or "".
func configuredPoint(path string) (string, error) {
	points, err := mountPoints("/etc/fstab", 1)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return deepest(points, path), err
}

// columns splits a line of a mount table. Any other kind of space is part of a path.
func columns(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' })
}

// mountPoints reads the given column of a mount table.
func mountPoints(table string, column int) ([]string, error) {
	file, err := os.Open(table)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var points []string
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		fields := columns(lines.Text())
		if len(fields) > column && !strings.HasPrefix(fields[0], "#") {
			points = append(points, unescape.Replace(fields[column]))
		}
	}
	return points, lines.Err()
}

// MountPoint returns the mount point of the filesystem that holds path.
func MountPoint(path string) (string, error) {
	points, err := allPoints()
	return deepest(points, path), err
}

func deepest(points []string, path string) string {
	found := ""
	for _, point := range points {
		if contains(point, path) && len(point) > len(found) {
			found = point
		}
	}
	return found
}

// allPoints lists where anything is mounted.
func allPoints() ([]string, error) { return mountPoints("/proc/self/mountinfo", 4) }

// diskFolders is where disks are mounted by custom.
var diskFolders = []string{"/mnt", "/media", "/run/media"}

func howToMount(point string) string { return "run:\n  sudo mount " + point }

const suitable = "choose a directory on ext4, XFS or Btrfs, or mount this one without uid, gid " +
	"and umask options; to see how it is mounted, run:\n  findmnt --target %s"

// othersNeedAccess is set where Jellyfin runs as another user than the owner of the videos.
const othersNeedAccess = true

// Resolve follows the links in path as far as it exists, because mount tables have none.
func Resolve(path string) string { return resolveLinks(path) }
