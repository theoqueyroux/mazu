// Package image names container images and finds their newer versions in a registry.
package image

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Image is a container image pinned by digest. The version only tells people and Newer what
// the digest is.
type Image struct {
	Repository string
	Version    Version
	Digest     string
}

var pinned = regexp.MustCompile(`^(.+):([^:@]+)@(sha256:[0-9a-f]{64})$`)

func (i Image) String() string { return fmt.Sprintf("%s:%s@%s", i.Repository, i.Version, i.Digest) }

// ByDigest is the name under which Docker stores the image.
func (i Image) ByDigest() string { return i.Repository + "@" + i.Digest }

// MarshalText writes the image the way Compose reads it.
func (i Image) MarshalText() ([]byte, error) { return []byte(i.String()), nil }

// UnmarshalText accepts only a version pinned by digest.
func (i *Image) UnmarshalText(text []byte) error {
	parts := pinned.FindStringSubmatch(string(text))
	if parts == nil {
		return fmt.Errorf("image %q: want <repository>:<version>@sha256:<digest>", text)
	}
	version, ok := ParseVersion(parts[2])
	if !ok {
		return fmt.Errorf("image %q: %q is not a stable version", text, parts[2])
	}
	*i = Image{Repository: parts[1], Version: version, Digest: parts[3]}
	return nil
}

// Version holds the numbers of a stable version, such as 12.4 or 5.0.0.3190.
type Version []int

func (v Version) String() string {
	parts := make([]string, len(v))
	for i, number := range v {
		parts[i] = strconv.Itoa(number)
	}
	return strings.Join(parts, ".")
}

// major is the number that changes with an incompatible version.
func (v Version) major() int { return v[0] }

// Newer reports whether v comes after other. Of 5.3 and 5.3.0, which are the same version,
// the longer one wins, because registries move the shorter one to every new patch.
func (v Version) Newer(other Version) bool { return slices.Compare(v, other) > 0 }

// stable leaves out previews, which carry a suffix, and a lone number, which is either a
// nightly build's date or a tag that moves.
// stable accepts a v in front, which the version leaves out.
var stable = regexp.MustCompile(`^v?\d{1,9}(\.\d{1,9}){1,3}$`)

// ParseVersion reads a stable version.
func ParseVersion(tag string) (Version, bool) {
	if !stable.MatchString(tag) {
		return nil, false
	}
	var version Version
	for part := range strings.SplitSeq(strings.TrimPrefix(tag, "v"), ".") {
		number, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		version = append(version, number)
	}
	return version, true
}
