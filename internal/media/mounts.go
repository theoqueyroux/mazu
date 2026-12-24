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
	mounted, err := mountPoints("/proc/self/mountinfo", 4)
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

func contains(directory, path string) bool {
	return directory == "/" || path == directory || strings.HasPrefix(path, directory+"/")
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
	points, err := mountPoints("/proc/self/mountinfo", 4)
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
