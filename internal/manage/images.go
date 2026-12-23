package manage

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"

	"github.com/theoqueyroux/projpira/internal/files"
	"github.com/theoqueyroux/projpira/internal/stack"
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

// addMissingImages gives an image to the services that have none, and leaves the others to
// an update: their configuration may need the version they run.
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
