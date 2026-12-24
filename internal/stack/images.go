package stack

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/theoqueyroux/mazu/internal/image"
)

// jellyfinSetup is a Compose service that always runs Jellyfin's image.
const jellyfinSetup = "jellyfin-setup"

// Images maps each service to the image it runs.
type Images map[string]image.Image

// imagesFile is a Compose file that adds only the images to the one with everything else.
type imagesFile struct {
	Services map[string]imagesEntry `json:"services"`
}

type imagesEntry struct {
	Image image.Image `json:"image"`
}

// MinimumImages returns the images this mazu was made for, of the services that run in Docker. It
// runs no older ones.
func MinimumImages() (Images, error) {
	content, err := files.ReadFile("files/images.json")
	if err != nil {
		return nil, err
	}
	images, err := ParseImages(content)
	maps.DeleteFunc(images, func(service string, _ image.Image) bool {
		return ByName(service).Native()
	})
	return images, err
}

// ParseImages reads what File returns.
func ParseImages(content []byte) (Images, error) {
	var file imagesFile
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("read the images: %w", err)
	}
	images := make(Images, len(file.Services))
	for service, entry := range file.Services {
		if service != jellyfinSetup {
			images[service] = entry.Image
		}
	}
	return images, nil
}

// File returns the Compose file that gives every service its image.
func (i Images) File() ([]byte, error) {
	file := imagesFile{Services: make(map[string]imagesEntry, len(i)+1)}
	for service, pinned := range i {
		file.Services[service] = imagesEntry{pinned}
	}
	if jellyfin, ok := i["jellyfin"]; ok {
		file.Services[jellyfinSetup] = imagesEntry{jellyfin}
	}
	return json.MarshalIndent(file, "", "  ")
}

// AtLeast returns a copy of i in which no version is below minimum's.
func (i Images) AtLeast(minimum Images) Images {
	raised := maps.Clone(i)
	for service, pinned := range minimum {
		if pinned.Version.Newer(raised[service].Version) {
			raised[service] = pinned
		}
	}
	return raised
}
