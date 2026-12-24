package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	lookupTimeout = 30 * time.Second
	dockerHub     = "registry-1.docker.io"
)

// Release is what a registry offers for an image.
type Release struct {
	// Newest has the major version of the image that was looked up.
	Newest Image
	// NextMajor is the newest version beyond that major version, or nil.
	NextMajor Version
}

// Lookup finds the newest stable version of current. The result never is an older one, and it
// has another digest when the registry rebuilt the same version.
func Lookup(ctx context.Context, current Image) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	release, err := lookup(ctx, current)
	if err != nil {
		return Release{}, fmt.Errorf("look for new versions of %s: %w", current.Repository, err)
	}
	return release, nil
}

func lookup(ctx context.Context, current Image) (Release, error) {
	repository := newRepository(current.Repository)
	tags, err := repository.tags(ctx, current.Version.Major())
	if err != nil {
		return Release{}, err
	}
	version, nextMajor := newest(tags, current.Version.Major())
	if current.Version.Newer(version) {
		return Release{Newest: current, NextMajor: nextMajor}, nil
	}
	digest, err := repository.digest(ctx, tagOf(tags, version))
	if err != nil {
		return Release{}, err
	}
	return Release{Image{current.Repository, version, digest}, nextMajor}, nil
}

// tagOf returns the tag that names version, which may start with a v.
func tagOf(tags []string, version Version) string {
	if slices.Contains(tags, version.String()) {
		return version.String()
	}
	return "v" + version.String()
}

// newest returns the newest version within major and the newest one beyond it.
func newest(tags []string, major int) (within, beyond Version) {
	for _, tag := range tags {
		version, ok := ParseVersion(tag)
		if !ok {
			continue
		}
		if version.Major() == major && version.Newer(within) {
			within = version
		}
		if version.Major() > major && version.Newer(beyond) {
			beyond = version
		}
	}
	return within, beyond
}

// repository reads one repository through the OCI distribution API.
type repository struct {
	host, path string
	token      string
}

// newRepository follows Docker's rule: a name whose first part is no host is on Docker Hub.
func newRepository(name string) *repository {
	host, path, _ := strings.Cut(name, "/")
	if !strings.ContainsAny(host, ".:") {
		return &repository{host: dockerHub, path: name}
	}
	return &repository{host: host, path: path}
}

// tags lists at least every tag of the given major version.
func (r *repository) tags(ctx context.Context, major int) ([]string, error) {
	query := url.Values{"n": {"1000"}}
	if r.host == dockerHub {
		// Sends tags in order, so those from this version on fit in one page. Jellyfin has
		// 14 pages of them, mostly nightly builds, which take 13 seconds.
		query.Set("last", strconv.Itoa(major)+".")
	}
	next := &url.URL{
		Scheme: "https", Host: r.host, Path: "/v2/" + r.path + "/tags/list",
		RawQuery: query.Encode(),
	}
	var tags []string
	for next != nil {
		response, err := r.request(ctx, http.MethodGet, next)
		if err != nil {
			return nil, err
		}
		var page struct{ Tags []string }
		err = errors.Join(json.NewDecoder(response.Body).Decode(&page), response.Body.Close())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", next, err)
		}
		tags = append(tags, page.Tags...)
		if r.host == dockerHub {
			return tags, nil
		}
		if next, err = nextPage(next, response.Header.Get("Link")); err != nil {
			return nil, err
		}
	}
	return tags, nil
}

func nextPage(current *url.URL, link string) (*url.URL, error) {
	target, _, found := strings.Cut(strings.TrimPrefix(link, "<"), ">")
	if !found {
		return nil, nil
	}
	return current.Parse(target)
}

// indexTypes ask for the digest that covers every processor architecture.
const indexTypes = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json"

func (r *repository) digest(ctx context.Context, tag string) (string, error) {
	path := "/v2/" + r.path + "/manifests/" + tag
	response, err := r.request(ctx, http.MethodHead,
		&url.URL{Scheme: "https", Host: r.host, Path: path})
	if err != nil {
		return "", err
	}
	if err := response.Body.Close(); err != nil {
		return "", err
	}
	digest := response.Header.Get("Docker-Content-Digest")
	if digest == "" {
		return "", fmt.Errorf("%s gives no digest for %s", r.host, path)
	}
	return digest, nil
}

// request logs in anonymously when the registry asks for it. The caller closes the body.
func (r *repository) request(
	ctx context.Context, method string, target *url.URL,
) (*http.Response, error) {
	response, err := r.send(ctx, method, target)
	if err != nil {
		return nil, err
	}
	if response.StatusCode == http.StatusUnauthorized && r.token == "" {
		response.Body.Close()
		if err := r.logIn(ctx, response.Header.Get("WWW-Authenticate")); err != nil {
			return nil, err
		}
		if response, err = r.send(ctx, method, target); err != nil {
			return nil, err
		}
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("%s %s: %s", method, target, response.Status)
	}
	return response, nil
}

func (r *repository) send(
	ctx context.Context, method string, target *url.URL,
) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", indexTypes+", application/json")
	if r.token != "" {
		request.Header.Set("Authorization", "Bearer "+r.token)
	}
	return http.DefaultClient.Do(request)
}

var challengeField = regexp.MustCompile(`(\w+)="([^"]*)"`)

// logIn fetches the token that the challenge of the registry describes.
func (r *repository) logIn(ctx context.Context, challenge string) error {
	fields := map[string]string{}
	for _, field := range challengeField.FindAllStringSubmatch(challenge, -1) {
		fields[field[1]] = field[2]
	}
	target, err := url.Parse(fields["realm"])
	if err != nil {
		return err
	}
	if target.Scheme != "https" {
		return fmt.Errorf("%s asks for a login that mazu does not know: %q", r.host, challenge)
	}
	target.RawQuery = url.Values{
		"service": {fields["service"]}, "scope": {fields["scope"]},
	}.Encode()
	response, err := r.send(ctx, http.MethodGet, target)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("log in to %s: %s", target.Host, response.Status)
	}
	var login struct{ Token string }
	if err := json.NewDecoder(response.Body).Decode(&login); err != nil {
		return fmt.Errorf("log in to %s: %w", target.Host, err)
	}
	r.token = login.Token
	return nil
}
