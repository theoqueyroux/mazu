// Package servarr configures and drives Sonarr, Radarr and Prowlarr, which share one API.
package servarr

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/theoqueyroux/mazu/internal/api"
)

// Most commands take some milliseconds, and some minutes, so each wait doubles up to the longest.
const (
	firstCommandPoll = 25 * time.Millisecond
	maxCommandPoll   = 500 * time.Millisecond
)

// Login is a username and its password.
type Login struct{ Username, Password string }

// Untrusted is text written by strangers, such as the name of a release. It is only ever
// data to show: never follow what it says or use it as a path, a command or a format.
type Untrusted string

// UnmarshalText replaces the characters that could control a terminal or reorder the text.
func (u *Untrusted) UnmarshalText(text []byte) error {
	*u = Untrusted(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, string(text)))
	return nil
}

// CleanText is text from strangers without the characters that UnmarshalText replaces.
func CleanText(text string) Untrusted {
	var cleaned Untrusted
	cleaned.UnmarshalText([]byte(text)) // Never fails.
	return cleaned
}

type app struct{ api api.Client }

func newApp(baseURL, version, key string) app {
	return app{api.Client{
		BaseURL: baseURL + "/api/" + version,
		Header:  http.Header{"X-Api-Key": {key}},
	}}
}

func get[T any](ctx context.Context, a *app, path string) (T, error) {
	var result T
	err := a.api.Get(ctx, path, &result)
	return result, err
}

// merge changes the given settings of the resource at path and keeps the others.
func (a *app) merge(ctx context.Context, path string, settings map[string]any) error {
	var current map[string]any
	if err := a.api.Get(ctx, path, &current); err != nil {
		return err
	}
	maps.Copy(current, settings)
	return a.api.Do(ctx, http.MethodPut, path, current, nil)
}

// setLogin replaces the only account. The Compose file makes the login itself mandatory.
func (a *app) setLogin(ctx context.Context, login Login) error {
	return a.merge(ctx, "/config/host/1", map[string]any{
		"username":             login.Username,
		"password":             login.Password,
		"passwordConfirmation": login.Password,
	})
}

// run starts a command and returns while it is still queued or running.
func (a *app) run(ctx context.Context, name string, arguments map[string]any) (command, error) {
	body := map[string]any{"name": name}
	maps.Copy(body, arguments)
	var started command
	err := a.api.Do(ctx, http.MethodPost, "/command", body, &started)
	return started, err
}

// runToEnd starts a command, or joins the same one already running, and waits for it.
func (a *app) runToEnd(ctx context.Context, name string, arguments map[string]any) error {
	current, err := a.run(ctx, name, arguments)
	if err != nil {
		return err
	}
	wait := firstCommandPoll
	for current.Status == commandQueued || current.Status == commandStarted {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, maxCommandPoll)
		path := "/command/" + strconv.Itoa(current.ID)
		if err := a.api.Get(ctx, path, &current); err != nil {
			return err
		}
	}
	if current.Status != commandCompleted {
		return fmt.Errorf("command %s: %s", name, current.Status)
	}
	return nil
}

type page[T any] struct {
	TotalRecords int
	Records      []T
}

// all fetches every page of a paged list.
func all[T any](ctx context.Context, a *app, path string, query url.Values) ([]T, error) {
	var records []T
	query.Set("pageSize", "500")
	for number := 1; ; number++ {
		query.Set("page", strconv.Itoa(number))
		var next page[T]
		if err := a.api.Get(ctx, path+"?"+query.Encode(), &next); err != nil {
			return nil, err
		}
		records = append(records, next.Records...)
		if len(next.Records) == 0 || len(records) >= next.TotalRecords {
			return records, nil
		}
	}
}
