package servarr

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
)

const subtitleExtensions = "srt,ass,ssa,sub,idx,vtt"

// library is what Sonarr and Radarr share: titles whose downloads end in a media folder.
type library struct {
	app
	root          string // Where the library lives inside the container.
	category      string // Where qBittorrent puts the downloads.
	categoryField string
	titles        string // The API resource of a film or series.
	titleID       string
	unknownItems  string
	refresh       string // The command that completes a new title.
	isNew         string
	events        map[string]any // The changes that Jellyfin hears about.
}

// Setup is what Sonarr and Radarr need to know about the other services.
type Setup struct {
	Login       Login
	QBittorrent Login
	JellyfinKey string // Empty when Jellyfin should not be told about new files.
}

// Configure sets up the login, imports, the media folder, qBittorrent and Jellyfin. It is
// safe to repeat. qBittorrent must be awake, and Jellyfin too when it has a key.
func (l *library) Configure(ctx context.Context, setup Setup) error {
	if err := l.setLogin(ctx, setup.Login); err != nil {
		return fmt.Errorf("set the login: %w", err)
	}
	if err := l.merge(ctx, "/config/mediamanagement/1", map[string]any{
		"copyUsingHardlinks":  true,
		"useScriptImport":     false,
		"importExtraFiles":    true,
		"extraFileExtensions": subtitleExtensions,
	}); err != nil {
		return fmt.Errorf("set up imports: %w", err)
	}
	if err := l.addRootFolder(ctx); err != nil {
		return fmt.Errorf("add the folder %s: %w", l.root, err)
	}
	if err := l.ensure(ctx, l.qbittorrent(setup.QBittorrent)); err != nil {
		return fmt.Errorf("connect to qBittorrent: %w", err)
	}
	if setup.JellyfinKey == "" {
		return nil
	}
	if err := l.ensure(ctx, l.jellyfin(setup.JellyfinKey)); err != nil {
		return fmt.Errorf("connect to Jellyfin: %w", err)
	}
	return nil
}

func (l *library) addRootFolder(ctx context.Context) error {
	var folders []struct{ Path string }
	if err := l.api.Get(ctx, "/rootfolder", &folders); err != nil {
		return err
	}
	for _, folder := range folders {
		if folder.Path == l.root {
			return nil
		}
	}
	return l.api.Do(ctx, http.MethodPost, "/rootfolder", map[string]any{"path": l.root}, nil)
}

func (l *library) qbittorrent(login Login) provider {
	return provider{
		path:           "/downloadclient",
		implementation: "QBittorrent",
		addressField:   "host",
		fields: map[string]any{
			"host":          "qbittorrent",
			"port":          8080,
			"username":      login.Username,
			"password":      login.Password,
			l.categoryField: l.category,
		},
		defaults: map[string]any{"name": "qBittorrent", "enable": true},
	}
}

func (l *library) jellyfin(key string) provider {
	defaults := map[string]any{"name": "Jellyfin"}
	maps.Copy(defaults, l.events)
	return provider{
		path:           "/notification",
		implementation: "MediaBrowser",
		addressField:   "host",
		fields:         map[string]any{"host": "jellyfin", "port": 8096, "apiKey": key},
		defaults:       defaults,
	}
}

// Profile is a named choice of acceptable qualities.
type Profile struct {
	ID   int
	Name string
}

// Profiles lists the quality profiles that a new title can use.
func (l *library) Profiles(ctx context.Context) ([]Profile, error) {
	var profiles []Profile
	err := l.api.Get(ctx, "/qualityprofile", &profiles)
	return profiles, err
}

func (l *library) lookup(ctx context.Context, term string, titles any) error {
	return l.api.Get(ctx, l.titles+"/lookup?term="+url.QueryEscape(term), titles)
}

// add puts the only title that matches term in the library, unless it is there already,
// and waits until the app knows everything about it.
func (l *library) add(
	ctx context.Context, term string, profileID int, options map[string]any,
) (int, error) {
	var found []map[string]any
	if err := l.lookup(ctx, term, &found); err != nil {
		return 0, err
	}
	if len(found) != 1 {
		return 0, fmt.Errorf("%s matches %d titles", term, len(found))
	}
	title := found[0]
	if id, ok := title["id"].(float64); ok && id > 0 {
		return int(id), nil
	}
	title["qualityProfileId"] = profileID
	title["rootFolderPath"] = l.root
	maps.Copy(title, options)
	var added struct{ ID int }
	if err := l.api.Do(ctx, http.MethodPost, l.titles, title, &added); err != nil {
		return 0, err
	}
	return added.ID, l.runToEnd(ctx, l.refresh, map[string]any{
		l.titleID + "s": []int{added.ID}, l.isNew: true,
	})
}

// SyncRSS looks for monitored titles among the newest releases of every indexer.
// Prowlarr and qBittorrent must be awake until the app is idle again.
func (l *library) SyncRSS(ctx context.Context) error {
	_, err := l.run(ctx, "RssSync", nil)
	return err
}
