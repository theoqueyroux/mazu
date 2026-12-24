package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/image"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// loadImages reads which image each service runs. There are none before the first install.
func loadImages(path string) (stack.Images, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stack.Images{}, nil
	}
	if err != nil {
		return nil, err
	}
	images, err := stack.ParseImages(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return images, nil
}

func (m *Manager) saveImages(images stack.Images) error {
	content, err := images.File()
	if err != nil {
		return err
	}
	return files.Write(m.paths.images(), content, 0o644)
}

func (m *Manager) setImage(service string, replacement image.Image) error {
	images, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	images[service] = replacement
	return m.saveImages(images)
}

// addMissingImages gives an image to the services that have none, and leaves the others to
// replaceImages: their configuration may need the version they run.
func (m *Manager) addMissingImages() error {
	images, err := stack.MinimumImages()
	if err != nil {
		return err
	}
	installed, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	maps.Copy(images, installed)
	return m.saveImages(images)
}

// outdatedImages returns the images of this mazu that are newer than the installed ones.
func (m *Manager) outdatedImages() (stack.Images, error) {
	installed, err := loadImages(m.paths.images())
	if err != nil {
		return nil, err
	}
	minimum, err := stack.MinimumImages()
	if err != nil {
		return nil, err
	}
	return changedImages(installed, installed.AtLeast(minimum)), nil
}

func changedImages(installed, wanted stack.Images) stack.Images {
	changed := stack.Images{}
	for service, target := range wanted {
		if target.String() != installed[service].String() {
			changed[service] = target
		}
	}
	return changed
}

// newestImages asks the registries for newer images. It returns what it found next to the
// error for the services whose registry did not answer.
func (m *Manager) newestImages(ctx context.Context) (stack.Images, error) {
	installed, err := loadImages(m.paths.images())
	if err != nil {
		return nil, err
	}
	minimum, err := stack.MinimumImages()
	if err != nil {
		return nil, err
	}
	wanted := installed.AtLeast(minimum)
	services := slices.Sorted(maps.Keys(wanted))
	releases := make([]image.Release, len(services))
	lookups := make([]func() error, len(services))
	for i, service := range services {
		current := wanted[service]
		releases[i].Newest = current
		lookups[i] = func() error {
			release, err := image.Lookup(ctx, current)
			if err == nil {
				releases[i] = release
			}
			return err
		}
	}
	err = parallel(lookups...)
	for i, service := range services {
		wanted[service] = releases[i].Newest
		if next := releases[i].NextMajor; next != nil {
			fmt.Fprintf(m.out, "%s %s exists; a later version of mazu will bring it\n",
				service, next)
		}
	}
	return changedImages(installed, wanted), err
}

// removeOldImages deletes the images that backups name and no service runs any more, which
// includes those that an interrupted update left behind.
func (m *Manager) removeOldImages(ctx context.Context) error {
	installed, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	var failures []error
	for _, s := range stack.Services {
		backups, err := m.listBackups(s.Name)
		if err != nil {
			return err
		}
		for _, backup := range backups {
			images, err := loadImages(filepath.Join(backup, "images.json"))
			if err != nil {
				return err
			}
			old, ok := images[s.Name]
			if !ok || old.ByDigest() == installed[s.Name].ByDigest() {
				continue
			}
			failures = append(failures, docker.NewClient().RemoveImage(ctx, old.ByDigest()))
		}
	}
	return errors.Join(failures...)
}
