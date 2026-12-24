package media

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
)

type mount struct{ point, source string }

var volumeUUID = regexp.MustCompile(`<key>VolumeUUID</key>\s*<string>([^<]+)</string>`)

// location names a directory by the UUID of its volume and its path in there. It is "" where no
// disk with a UUID tells, as on a network share.
func location(directory *os.File) (string, mount, error) {
	path, err := openPath(directory)
	if err != nil {
		return "", mount{}, err
	}
	var disk syscall.Statfs_t
	if err := syscall.Fstatfs(int(directory.Fd()), &disk); err != nil {
		return "", mount{}, fmt.Errorf("find the disk of %s: %w", path, err)
	}
	found := mount{point: text(disk.Mntonname[:]), source: text(disk.Mntfromname[:])}
	if found.point == dataVolume {
		found.point = "/"
	}
	if !strings.HasPrefix(found.source, "/dev/") {
		return "", found, nil
	}
	output, err := exec.Command("diskutil", "info", "-plist", found.source).Output()
	if err != nil {
		return "", mount{}, fmt.Errorf("diskutil info %s: %w", found.source, err)
	}
	uuid := volumeUUID.FindSubmatch(output)
	if uuid == nil {
		return "", found, nil
	}
	inside := strings.TrimPrefix(strings.TrimPrefix(path, strings.TrimSuffix(found.point, "/")), "/")
	return string(uuid[1]) + ":/" + inside, found, nil
}
