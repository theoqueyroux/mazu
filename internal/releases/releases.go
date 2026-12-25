// Package releases knows the versions of mazu itself and where GitHub has them.
package releases

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/files"
)

const (
	page = "https://github.com/theoqueyroux/mazu/releases"
	// Development is the tag of the prerelease with the newest commit. GitHub never calls a
	// prerelease the latest one.
	Development = "dev"

	lookupTimeout = 30 * time.Second
)

// stamped is set by nix/package.nix, since a build without the repository knows no version.
var stamped string

// Current is the version of this mazu, such as v0.1.2. Between releases it is one that Go makes up,
// which comes after the last release and before the next.
func Current() string {
	if stamped != "" {
		return stamped
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Main.Version
}

var pattern = regexp.MustCompile(
	`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})(?:-([0-9A-Za-z.-]+))?(?:\+.*)?$`)

type version struct {
	numbers [3]int
	preview string // Starts with the time of the commit, or is empty for a release.
}

// parse refuses v0.0.0, which Go gives to a clone without tags.
func parse(text string) (version, bool) {
	parts := pattern.FindStringSubmatch(text)
	if parts == nil {
		return version{}, false
	}
	parsed := version{preview: parts[4]}
	for i := range parsed.numbers {
		parsed.numbers[i], _ = strconv.Atoi(parts[i+1]) // The pattern leaves only digits.
	}
	return parsed, parsed.numbers != [3]int{}
}

// IsKnown reports whether version can be compared with others.
func IsKnown(version string) bool {
	_, ok := parse(version)
	return ok
}

// Newer reports whether version comes after other. Nothing is newer than an unknown version.
func Newer(version, other string) bool {
	a, known := parse(version)
	b, alsoKnown := parse(other)
	if !known || !alsoKnown {
		return false
	}
	for i := range a.numbers {
		if a.numbers[i] != b.numbers[i] {
			return a.numbers[i] > b.numbers[i]
		}
	}
	if a.preview == "" || b.preview == "" {
		return a.preview == "" && b.preview != ""
	}
	return a.preview > b.preview
}

// Name is what users read.
func Name(version string) string {
	parsed, ok := parse(version)
	if !ok {
		return "mazu of an unknown version"
	}
	if parsed.preview == "" {
		return fmt.Sprintf("mazu %d.%d.%d",
			parsed.numbers[0], parsed.numbers[1], parsed.numbers[2])
	}
	commit := parsed.preview[strings.LastIndexAny(parsed.preview, "-.")+1:]
	return "mazu " + Development + " " + commit[:min(7, len(commit))]
}

// Latest asks GitHub for the version of the newest release.
func Latest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	// The page of the release has its tag as its address. Unlike the API, it has no low limit for
	// everyone behind one address.
	response, err := get(ctx, http.MethodHead, page+"/latest", http.StatusFound)
	if err != nil {
		return "", fmt.Errorf("look for a new version of mazu: %w", err)
	}
	defer response.Body.Close()
	tag := path.Base(response.Header.Get("Location"))
	if parsed, ok := parse(tag); !ok || parsed.preview != "" {
		return "", errors.New("look for a new version of mazu: GitHub names no release")
	}
	return tag, nil
}

// get follows redirects unless one is what the caller wants.
func get(ctx context.Context, method, url string, want int) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{}
	if want == http.StatusFound {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != want {
		response.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	return response, nil
}

// Binary is the file of a release for this machine.
type Binary struct{ url, sum string }

// Find returns the binary of the release with that tag.
func Find(ctx context.Context, tag string) (Binary, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	folder := page + "/download/" + tag + "/"
	response, err := get(ctx, http.MethodGet, folder+"SHA256SUMS", http.StatusOK)
	if err != nil {
		return Binary{}, fmt.Errorf("read the checksums of mazu: %w", err)
	}
	defer response.Body.Close()
	name := "mazu-" + runtime.GOOS + "-" + runtime.GOARCH
	lines := bufio.NewScanner(response.Body)
	for lines.Scan() {
		if sum, ok := strings.CutSuffix(lines.Text(), "  "+name); ok && len(sum) == 64 {
			return Binary{folder + name, sum}, nil
		}
	}
	if err := lines.Err(); err != nil {
		return Binary{}, fmt.Errorf("read the checksums of mazu: %w", err)
	}
	return Binary{}, fmt.Errorf("the release %s has no %s", tag, name)
}

// Is reports whether the file at path is this binary already.
func (b Binary) Is(path string) (bool, error) {
	sum, err := files.Sum(path)
	return sum == b.sum, err
}

// Download writes the binary to path and fails if it does not match its checksum.
func (b Binary) Download(ctx context.Context, path string) error {
	return files.Download(ctx, b.url, b.sum, path)
}
