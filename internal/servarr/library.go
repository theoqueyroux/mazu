package servarr

import (
	"context"
	"errors"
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
	files         string // The API resource of the videos in the library.
	refresh       string // The command that completes a new title.
	isNew         string
}

// Configure sets up the login, imports, the media folder, qBittorrent and the
// indexers that are there. It is safe to repeat. qBittorrent must be awake.
func (l *library) Configure(ctx context.Context, login Login) error {
	if err := l.setLogin(ctx, login); err != nil {
		return fmt.Errorf("set the login: %w", err)
	}
	if err := l.merge(ctx, "/config/mediamanagement/1", map[string]any{
		"copyUsingHardlinks":  true,
		"useScriptImport":     false,
		"importExtraFiles":    true,
		"extraFileExtensions": subtitleExtensions,
		// Any other value lets a corrected release replace a video that is there already.
		"downloadPropersAndRepacks": "doNotPrefer",
	}); err != nil {
		return fmt.Errorf("set up imports: %w", err)
	}
	if err := l.addRootFolder(ctx); err != nil {
		return fmt.Errorf("add the folder %s: %w", l.root, err)
	}
	if err := l.ensure(ctx, l.qbittorrent(login)); err != nil {
		return fmt.Errorf("connect to qBittorrent: %w", err)
	}
	if err := l.ExpectOriginal(ctx); err != nil {
		return fmt.Errorf("set up the languages of the indexers: %w", err)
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

func (l *library) lookup(ctx context.Context, term string, titles any) error {
	return l.api.Get(ctx, l.titles+"/lookup?term="+url.QueryEscape(term), titles)
}

// ErrNoTitle means that no film or series has the ID.
var ErrNoTitle = errors.New("no title has this ID")

func findTitle[T any](ctx context.Context, a *app, path string) (T, error) {
	found, err := get[[]T](ctx, a, path)
	if err == nil && len(found) == 0 {
		err = ErrNoTitle
	}
	if err != nil {
		var zero T
		return zero, err
	}
	return found[0], nil
}

// add puts the only title that matches term in the library, unless it is there already,
// and waits until the app knows everything about it. It reports whether the title is new.
func (l *library) add(
	ctx context.Context, term string, profileID int, options func(title map[string]any) map[string]any,
) (id int, added bool, err error) {
	var found []map[string]any
	if err := l.lookup(ctx, term, &found); err != nil {
		return 0, false, err
	}
	if len(found) == 0 {
		return 0, false, ErrNoTitle
	}
	if len(found) > 1 {
		return 0, false, fmt.Errorf("%s matches %d titles", term, len(found))
	}
	title := found[0]
	if id, ok := title["id"].(float64); ok && id > 0 {
		return int(id), false, nil
	}
	title["qualityProfileId"] = profileID
	title["rootFolderPath"] = l.root
	maps.Copy(title, options(title))
	var created struct{ ID int }
	if err := l.api.Do(ctx, http.MethodPost, l.titles, title, &created); err != nil {
		return 0, false, err
	}
	return created.ID, true, l.runToEnd(ctx, l.refresh, map[string]any{
		l.titleID + "s": []int{created.ID}, l.isNew: true,
	})
}

// Forget takes a title out of the library and deletes no file.
func (l *library) Forget(ctx context.Context, titleID int) error {
	path := fmt.Sprintf("%s/%d?deleteFiles=false", l.titles, titleID)
	return l.api.Do(ctx, http.MethodDelete, path, nil, nil)
}
