package media

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// inode is a file itself, whatever its names are: an import gives the file of a download a second
// name in the library.
type inode struct{ device, number uint64 }

// Links tells to which titles of the library a file belongs, by any of its names.
type Links struct{ folders map[inode][]string }

// ReadLinks looks at every file of the library below path, the folder that Prepare made.
func ReadLinks(path string) (Links, error) {
	links := Links{map[inode][]string{}}
	for _, library := range libraries {
		titles, err := os.ReadDir(filepath.Join(path, library))
		if err != nil {
			return Links{}, err
		}
		for _, title := range titles {
			folder := filepath.Join(path, library, title.Name())
			if err := everyFile(folder, func(_ string, info fs.FileInfo) {
				file, _ := identify(info)
				links.folders[file] = append(links.folders[file], folder)
			}); err != nil {
				return Links{}, err
			}
		}
	}
	return links, nil
}

// Folders returns the folders of the titles that have the file at path. A file that does not exist
// is in none.
func (l Links) Folders(path string) ([]string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, _ := identify(info)
	return l.folders[file], nil
}

// ReadTitle describes the folder of one title, also if it is not there or has no video.
func ReadTitle(folder string) (Title, error) {
	title := Title{Name: filepath.Base(folder)}
	if err := checkDirectory(folder); errors.Is(err, fs.ErrNotExist) {
		return title, nil
	} else if err != nil {
		return title, err
	}
	err := everyFile(folder, title.add)
	slices.Sort(title.Seasons)
	title.Seasons = slices.Compact(title.Seasons)
	return title, err
}

// Freed returns the space that comes back if folder and downloads, which are files, are deleted. A
// file only counts if it has no other name.
func Freed(folder string, downloads []string) (int64, error) {
	type names struct {
		left  uint64
		bytes int64
	}
	found := map[inode]*names{}
	count := func(_ string, info fs.FileInfo) {
		file, links := identify(info)
		if found[file] == nil {
			found[file] = &names{links, info.Size()}
		}
		found[file].left--
	}
	for _, path := range append([]string{folder}, downloads...) {
		if err := everyFile(path, count); err != nil {
			return 0, err
		}
	}
	var bytes int64
	for _, file := range found {
		if file.left == 0 {
			bytes += file.bytes
		}
	}
	return bytes, nil
}

// Exists reports whether anything is at one of paths.
func Exists(paths ...string) (bool, error) {
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
			return err == nil, err
		}
	}
	return false, nil
}

// IsMainVideo reports whether path, relative to its download, is a video and no sample or extra.
func IsMainVideo(path string) bool {
	if !isVideo(path) {
		return false
	}
	parts := strings.Split(strings.ToLower(filepath.ToSlash(path)), "/")
	last := len(parts) - 1
	parts[last] = strings.TrimSuffix(parts[last], filepath.Ext(parts[last]))
	return !slices.ContainsFunc(parts, func(part string) bool {
		return slices.Contains([]string{"sample", "samples", "extras", "featurettes"}, part)
	})
}

func identify(info fs.FileInfo) (file inode, links uint64) {
	stat := info.Sys().(*syscall.Stat_t)
	return inode{uint64(stat.Dev), uint64(stat.Ino)}, uint64(stat.Nlink)
}

// everyFile calls use for the files at path or below, hidden ones too. It follows no link, and what
// is moved or deleted meanwhile is no error.
func everyFile(path string, use func(path string, info fs.FileInfo)) error {
	return filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			var info fs.FileInfo
			if info, err = entry.Info(); err == nil {
				use(path, info)
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}
