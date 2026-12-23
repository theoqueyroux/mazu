package qbittorrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/theoqueyroux/projpira/internal/activity"
	"github.com/theoqueyroux/projpira/internal/api"
)

const (
	// trustedHost passes qBittorrent's host check, whose port check a published port fails.
	trustedHost  = "localhost"
	maxErrorBody = 512
)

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

// EnsureCategories creates the categories of Radarr and Sonarr unless they exist.
func (c *Client) EnsureCategories(ctx context.Context) error {
	var existing map[string]any
	if err := c.call(ctx, http.MethodGet, "torrents/categories", nil, &existing); err != nil {
		return err
	}
	for _, name := range []string{"radarr", "sonarr"} {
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
		if state := t.State.Activity(); state != activity.Idle {
			return state, nil
		}
	}
	return activity.Idle, nil
}

// Cancel removes an unfinished download and its partial data. It refuses any other torrent.
func (c *Client) Cancel(ctx context.Context, hash string) error {
	torrent, err := c.find(ctx, hash)
	if err != nil {
		return err
	}
	if err := torrent.checkCancel(); err != nil {
		return fmt.Errorf("cancel %q: %w", torrent.Name, err)
	}
	form := url.Values{"hashes": {torrent.Hash}, "deleteFiles": {"true"}}
	return c.call(ctx, http.MethodPost, "torrents/delete", form, nil)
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
	switch t.State {
	case CheckingIncomplete, CheckingComplete, CheckingResumeData, Moving:
		return errors.New("its files are being checked or moved; try again later")
	}
	if t.CompletedAt > 0 || t.Progress >= 1 {
		return errors.New("it is already complete")
	}
	if !inDownloads(t.SavePath) || t.DownloadPath != "" && !inDownloads(t.DownloadPath) {
		return errors.New("its files are outside " + downloads)
	}
	return nil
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
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return statusError(method, endpoint, response)
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("%s %s: decode: %w", method, endpoint, err)
	}
	return nil
}

func statusError(method, endpoint string, response *http.Response) error {
	text, err := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	if err != nil {
		return fmt.Errorf("%s %s: %s: %w", method, endpoint, response.Status, err)
	}
	return &api.StatusError{
		Method: method, Path: endpoint, Code: response.StatusCode,
		Body: strings.TrimSpace(string(text)),
	}
}

// sessionReset is longer than qBittorrent takes, after it accepts a new login, to end every
// session. One that starts before that is refused.
const sessionReset = time.Second

// ChangeLogin replaces the login. The client only works again with the new one.
func (c *Client) ChangeLogin(ctx context.Context, username, password string) error {
	preferences, err := json.Marshal(map[string]string{
		"web_ui_username": username,
		"web_ui_password": password,
	})
	if err != nil {
		return err
	}
	form := url.Values{"json": {string(preferences)}}
	if err := c.call(ctx, http.MethodPost, "app/setPreferences", form, nil); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(sessionReset):
		return nil
	}
}
