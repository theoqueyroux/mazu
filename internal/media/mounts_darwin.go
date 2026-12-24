package media

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// volumes is where macOS mounts every disk but its own.
const volumes = "/Volumes"

// dataVolume holds what users see at the root of the system disk.
const dataVolume = "/System/Volumes/Data"

var diskFolders = []string{volumes}

func howToMount(point string) string { return "connect the disk of " + point }

const suitable = "choose a folder on a disk in APFS or Mac OS Extended, as Disk Utility " +
	"shows for %s"

// othersNeedAccess is false because Jellyfin and Docker Desktop run as the user here.
const othersNeedAccess = false

// unmountedPoint returns the mount point below /Volumes that should hold path but is none, or "".
// It asks the system instead of the disk, so that it wakes none.
func unmountedPoint(path string) (string, error) {
	inside, ok := strings.CutPrefix(path, volumes+"/")
	if !ok {
		return "", nil
	}
	name, _, _ := strings.Cut(inside, "/")
	point := volumes + "/" + name
	var disk syscall.Statfs_t
	err := syscall.Statfs(point, &disk)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("find the disk of %s: %w", path, err)
	}
	// A plain folder that was left there is on the system disk.
	if holder := text(disk.Mntonname[:]); err != nil || holder == "/" || holder == dataVolume {
		return point, nil
	}
	return "", nil
}

// Present reports whether the disk of path is there, without reading it.
func Present(path string) bool {
	unmounted, err := unmountedPoint(path)
	return err == nil && unmounted == ""
}

func allPoints() ([]string, error) {
	count, err := syscall.Getfsstat(nil, noWait)
	if err != nil {
		return nil, err
	}
	disks := make([]syscall.Statfs_t, count+8) // Some may appear meanwhile.
	if count, err = syscall.Getfsstat(disks, noWait); err != nil {
		return nil, err
	}
	points := make([]string, count)
	for i, disk := range disks[:count] {
		points[i] = text(disk.Mntonname[:])
	}
	return points, nil
}

// noWait is MNT_NOWAIT: it takes what the system knows instead of asking each disk.
const noWait = 2

func text(field []int8) string {
	content := make([]byte, len(field))
	for i, char := range field {
		content[i] = byte(char)
	}
	name, _, _ := bytes.Cut(content, []byte{0})
	return string(name)
}

// getPath is F_GETPATH.
const getPath = 50

// openPath returns where an open file is, spelled as on the disk.
func openPath(file *os.File) (string, error) {
	var buffer [1024]byte
	_, _, failure := syscall.Syscall(
		syscall.SYS_FCNTL, file.Fd(), getPath, uintptr(unsafe.Pointer(&buffer[0])))
	if failure != 0 {
		return "", os.NewSyscallError("fcntl", failure)
	}
	path, _, _ := bytes.Cut(buffer[:], []byte{0})
	return strings.TrimPrefix(string(path), dataVolume), nil
}

// Resolve follows the links in path as far as it exists and spells it as on the disk: macOS ignores
// the case of names, but comparing paths does not.
func Resolve(path string) string {
	resolved := resolveLinks(path)
	existing, missing := resolved, ""
	for existing != "/" {
		file, err := os.Open(existing)
		if err == nil {
			spelled, err := openPath(file)
			file.Close()
			if err != nil {
				return resolved
			}
			return strings.TrimSuffix(spelled, "/") + missing
		}
		cut := strings.LastIndexByte(existing, '/')
		if cut < 0 {
			return resolved // It is no absolute path.
		}
		existing, missing = existing[:max(cut, 1)], existing[cut:]+missing
	}
	return resolved
}
