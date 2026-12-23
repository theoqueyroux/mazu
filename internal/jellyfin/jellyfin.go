// Package jellyfin sets up a Jellyfin server and reports what it is doing.
package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/theoqueyroux/projpira/internal/api"
)

// identity is how projpira introduces itself: Jellyfin refuses a login without it.
const identity = `MediaBrowser Client="projpira", Device="projpira", ` +
	`DeviceId="projpira", Version="1"`

// keyName is the name of projpira's API key in Jellyfin's dashboard.
const keyName = "projpira"

// Client talks to one Jellyfin server with an API key.
type Client struct {
	api api.Client
}

// New returns a client for the server at baseURL, given the key Login returned.
func New(baseURL, key string) *Client {
	return &Client{api: newAPI(baseURL, key)}
}

func newAPI(baseURL, token string) api.Client {
	authorization := identity
	if token != "" {
		authorization += fmt.Sprintf(", Token=%q", token)
	}
	return api.Client{
		BaseURL: baseURL,
		Header:  http.Header{"Authorization": {authorization}},
	}
}

// SetupInput is what the jellyfin-setup container reads from standard input.
func SetupInput(username, password string) ([]byte, error) {
	return json.Marshal(map[string]string{"Name": username, "Password": password})
}

// Login returns projpira's API key, creating it when the server has none.
func Login(ctx context.Context, baseURL, username, password string) (key string, err error) {
	token, err := authenticate(ctx, baseURL, username, password)
	if err != nil {
		return "", fmt.Errorf("log in to Jellyfin as %s: %w", username, err)
	}
	session := newAPI(baseURL, token)
	defer func() { err = errors.Join(err, logout(ctx, &session)) }()
	if key, err = findKey(ctx, &session); err != nil || key != "" {
		return key, err
	}
	path := "/Auth/Keys?app=" + url.QueryEscape(keyName)
	if err := session.Do(ctx, http.MethodPost, path, nil, nil); err != nil {
		return "", err
	}
	if key, err = findKey(ctx, &session); err == nil && key == "" {
		err = errors.New("the API key is missing right after its creation")
	}
	return key, err
}

func authenticate(ctx context.Context, baseURL, username, password string) (string, error) {
	client := newAPI(baseURL, "")
	body := map[string]string{"Username": username, "Pw": password}
	var result struct{ AccessToken string }
	err := client.Do(ctx, http.MethodPost, "/Users/AuthenticateByName", body, &result)
	return result.AccessToken, err
}

func logout(ctx context.Context, session *api.Client) error {
	return session.Do(ctx, http.MethodPost, "/Sessions/Logout", nil, nil)
}

func findKey(ctx context.Context, session *api.Client) (string, error) {
	var keys struct {
		Items []struct{ AppName, AccessToken string }
	}
	if err := session.Get(ctx, "/Auth/Keys", &keys); err != nil {
		return "", err
	}
	for _, key := range keys.Items {
		if key.AppName == keyName {
			return key.AccessToken, nil
		}
	}
	return "", nil
}
