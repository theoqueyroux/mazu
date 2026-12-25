package qbittorrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/activity"
	"github.com/theoqueyroux/mazu/internal/api"
)

// trustedHost passes qBittorrent's host check, whose port check a published port fails.
const trustedHost = "localhost"

// maxQuietMinutes is a week. A complete download without a peer for that long stops, as it does at
// its ratio, and Radarr or Sonarr remove it once it is imported. Otherwise it would stay forever
// and hold the space of a video that the user deletes from the library.
const maxQuietMinutes = 7 * 24 * 60

// Client calls one qBittorrent. Its session renews itself, so it can be kept.
type Client struct {
	baseURL, username, password string
	http                        http.Client
}

// NewClient returns a client for the Web API at baseURL, such as http://127.0.0.1:18080.
func NewClient(baseURL, username, password string) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &Client{
		baseURL: baseURL, username: username, password: password, http: http.Client{Jar: jar},
	}, nil
}

// Configure sets what the first configuration cannot: the categories, whether their downloads are
// shared, and an end for those that nobody asks for. It is safe to repeat.
func (c *Client) Configure(ctx context.Context, seeding bool) error {
	if err := c.ensureCategories(ctx); err != nil {
		return err
	}
	if err := c.SetSeeding(ctx, seeding); err != nil {
		return err
	}
	return c.setPreferences(ctx, map[string]any{
		"max_inactive_seeding_time_enabled": true,
		"max_inactive_seeding_time":         maxQuietMinutes,
	})
}

// categories are those of Radarr and Sonarr.
var categories = []string{"radarr", "sonarr"}

// SetSeeding decides whether the downloads of Radarr and Sonarr are shared up to the limits for all
// of qBittorrent, or stop once they are complete. Only their categories get the limit that stops
// them. Radarr and Sonarr do not look at it, but at the one for all: with that at 0, they would
// move files out of a download instead of linking them, and break one that is imported in part.
func (c *Client) SetSeeding(ctx context.Context, on bool) error {
	limits := url.Values{
		"ratioLimit": {"-2"}, "shareLimitsMode": {"Default"}, "shareLimitAction": {"Default"},
	}
	if !on {
		// The user may have chosen another action for all, such as to delete the files.
		limits = url.Values{
			"ratioLimit": {"0"}, "shareLimitsMode": {"MatchAny"}, "shareLimitAction": {"Stop"},
		}
	}
	for _, name := range categories {
		limits.Set("category", name)
		if err := c.call(ctx, http.MethodPost, "torrents/editCategory", limits, nil); err != nil {
			return err
		}
	}
	return nil
}

// LetGo allows Radarr or Sonarr to remove a download that stopped without being shared. They still
// check themselves that it is imported.
func (c *Client) LetGo(ctx context.Context, torrent Torrent) error {
	form := url.Values{
		"hashes": {torrent.Hash}, "ratioLimit": {"0"},
		"seedingTimeLimit": {"-2"}, "inactiveSeedingTimeLimit": {"-2"},
		"shareLimitsMode": {"MatchAny"}, "shareLimitAction": {"Stop"},
	}
	return c.call(ctx, http.MethodPost, "torrents/setShareLimits", form, nil)
}

// IsSharing reports whether a complete download is there for others, also if nobody asks for it.
func (c *Client) IsSharing(ctx context.Context) (bool, error) {
	torrents, err := c.Torrents(ctx)
	return slices.ContainsFunc(torrents, func(t Torrent) bool {
		return t.State.IsShared() || t.State == StalledUploading || t.State == QueuedUploading
	}), err
}

// ensureCategories creates the categories of Radarr and Sonarr unless they exist.
func (c *Client) ensureCategories(ctx context.Context) error {
	var existing map[string]any
	if err := c.call(ctx, http.MethodGet, "torrents/categories", nil, &existing); err != nil {
		return err
	}
	for _, name := range categories {
		if _, ok := existing[name]; ok {
			continue
		}
		form := url.Values{"category": {name}}
		if err := c.call(ctx, http.MethodPost, "torrents/createCategory", form, nil); err != nil {
			return err
		}
	}
	return nil
}

// Torrents lists every download.
func (c *Client) Torrents(ctx context.Context) ([]Torrent, error) {
	var torrents []Torrent
	err := c.call(ctx, http.MethodGet, "torrents/info", nil, &torrents)
	return torrents, err
}

// Activity is Idle only when every torrent is, so the result of a failed call never is.
func (c *Client) Activity(ctx context.Context) (activity.State, error) {
	torrents, err := c.Torrents(ctx)
	if err != nil {
		return activity.Unknown, err
	}
	for _, t := range torrents {
		if state := t.Activity(); state != activity.Idle {
			return state, nil
		}
	}
	return activity.Idle, nil
}

// Cancel removes an unfinished download and its partial data. It refuses any other torrent.
func (c *Client) Cancel(ctx context.Context, hash string) error {
	return c.remove(ctx, hash, Torrent.checkCancel)
}

// Delete removes a download with its files, complete or not.
func (c *Client) Delete(ctx context.Context, hash string) error {
	return c.remove(ctx, hash, Torrent.checkFiles)
}

func (c *Client) remove(ctx context.Context, hash string, check func(Torrent) error) error {
	torrent, err := c.find(ctx, hash)
	if err != nil {
		return err
	}
	if err := check(torrent); err != nil {
		return fmt.Errorf("remove %q: %w", torrent.Name, err)
	}
	form := url.Values{"hashes": {torrent.Hash}, "deleteFiles": {"true"}}
	return c.call(ctx, http.MethodPost, "torrents/delete", form, nil)
}

// Files returns where the files of a torrent are or will be, relative to its SavePath, or to its
// DownloadPath while it is incomplete.
func (c *Client) Files(ctx context.Context, hash string) ([]string, error) {
	var files []struct{ Name string }
	endpoint := "torrents/files?" + url.Values{"hash": {hash}}.Encode()
	if err := c.call(ctx, http.MethodGet, endpoint, nil, &files); err != nil {
		return nil, err
	}
	names := make([]string, len(files))
	for i, file := range files {
		if !filepath.IsLocal(file.Name) {
			return nil, fmt.Errorf("a file of %s is outside its folder", hash)
		}
		names[i] = file.Name
	}
	return names, nil
}

// find compares hashes itself, because the API gives "all" and "|" a meaning.
func (c *Client) find(ctx context.Context, hash string) (Torrent, error) {
	torrents, err := c.Torrents(ctx)
	if err != nil {
		return Torrent{}, err
	}
	for _, t := range torrents {
		if strings.EqualFold(t.Hash, hash) {
			return t, nil
		}
	}
	return Torrent{}, fmt.Errorf("no download has the hash %q", hash)
}

func (t Torrent) checkCancel() error {
	if t.CompletedAt > 0 || t.Progress >= 1 {
		return errors.New("it is already complete")
	}
	return t.checkFiles()
}

func (t Torrent) checkFiles() error {
	if t.State.IsUnsettled() {
		return errors.New("its files are being checked or moved; try again later")
	}
	if !t.InDownloads() {
		return errors.New("its files are outside " + downloads)
	}
	return nil
}

// InDownloads reports whether the torrent only has files where mazu puts those of downloads.
func (t Torrent) InDownloads() bool {
	return inDownloads(t.SavePath) && (t.DownloadPath == "" || inDownloads(t.DownloadPath))
}

func inDownloads(folder string) bool {
	return strings.HasPrefix(path.Clean(folder)+"/", downloads+"/")
}

// call sends form and decodes the response into result. Either may be nil.
func (c *Client) call(
	ctx context.Context, method, endpoint string, form url.Values, result any,
) error {
	endpoint = "/api/v2/" + endpoint
	body := strings.NewReader(form.Encode())
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+endpoint, body)
	if err != nil {
		return err
	}
	request.Host = trustedHost
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// qBittorrent logs in with these and sets a cookie, then ignores them until it expires.
	request.SetBasicAuth(c.username, c.password)
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	return api.Decode(method, endpoint, response, result)
}

// setPreferences keeps the preferences that it does not name.
func (c *Client) setPreferences(ctx context.Context, preferences map[string]any) error {
	text, err := json.Marshal(preferences)
	if err != nil {
		return err
	}
	form := url.Values{"json": {string(text)}}
	return c.call(ctx, http.MethodPost, "app/setPreferences", form, nil)
}

// sessionReset is longer than qBittorrent takes, after it accepts a new login, to end every
// session. One that starts before that is refused.
const sessionReset = time.Second

// ChangeLogin replaces the login. The client only works again with the new one.
func (c *Client) ChangeLogin(ctx context.Context, username, password string) error {
	if err := c.setPreferences(ctx, map[string]any{
		"web_ui_username": username,
		"web_ui_password": password,
	}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(sessionReset):
		return nil
	}
}
