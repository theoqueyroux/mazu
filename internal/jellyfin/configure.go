package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
)

type library struct {
	name, kind, folder string
}

var libraries = []library{
	{name: "Movies", kind: "movies", folder: "movies"},
	{name: "Series", kind: "tvshows", folder: "series"},
}

// libraryOptions makes Jellyfin watch the media for new files, but not write next to it, because
// it is mounted read-only, nor decode it in the background.
var libraryOptions = map[string]any{
	"EnableRealtimeMonitor":          true,
	"SaveLocalMetadata":              false,
	"MetadataSavers":                 []string{},
	"SaveSubtitlesWithMedia":         false,
	"SaveLyricsWithMedia":            false,
	"SaveTrickplayWithMedia":         false,
	"EnableChapterImageExtraction":   false,
	"EnableTrickplayImageExtraction": false,
}

// networkSettings trusts no proxy, so nobody can forge an address with X-Forwarded-For,
// and does not announce the server.
var networkSettings = map[string]any{
	"KnownProxies":  []any{},
	"AutoDiscovery": false,
}

// serverSettings make a new video show up in seconds instead of a minute and a half: the first
// waits after a change in the library, the second before open pages hear of it. Imports are
// hardlinks, so no file is still growing by then.
var serverSettings = map[string]any{
	"LibraryMonitorDelay":   5.0,
	"LibraryUpdateDuration": 5.0,
}

// taskTriggers replaces when Jellyfin runs its own tasks, by task key. The server sleeps when
// unused, so it scans as it wakes, and it fetches no plugin updates.
var taskTriggers = map[string][]any{
	"RefreshLibrary": {map[string]any{"Type": "StartupTrigger"}},
	"PluginUpdates":  {},
}

// Machine is what Jellyfin has where it runs.
type Machine struct {
	// Library is the folder of the library, as Jellyfin sees it.
	Library string
	// Converter is the hardware that converts videos, in the words of Jellyfin, or "" if none does.
	Converter string
}

// Configure applies mazu's settings. It leaves alone the options of libraries that exist,
// and it writes nothing when the server already matches.
func (c *Client) Configure(ctx context.Context, machine Machine) error {
	const path = "/System/Configuration"
	if err := c.change(ctx, path+"/network", networkSettings); err != nil {
		return fmt.Errorf("configure Jellyfin's network: %w", err)
	}
	if err := c.change(ctx, path, serverSettings); err != nil {
		return fmt.Errorf("configure Jellyfin: %w", err)
	}
	if machine.Converter != "" {
		encoding := map[string]any{"HardwareAccelerationType": machine.Converter}
		if err := c.change(ctx, path+"/encoding", encoding); err != nil {
			return fmt.Errorf("let Jellyfin convert videos with the hardware: %w", err)
		}
	}
	if err := c.configureTasks(ctx); err != nil {
		return fmt.Errorf("configure Jellyfin's scheduled tasks: %w", err)
	}
	if err := c.addLibraries(ctx, machine.Library); err != nil {
		return fmt.Errorf("add Jellyfin's libraries: %w", err)
	}
	return nil
}

// change keeps the settings at path that wanted does not name.
func (c *Client) change(ctx context.Context, path string, wanted map[string]any) error {
	var settings map[string]any
	if err := c.api.Get(ctx, path, &settings); err != nil {
		return err
	}
	changed := false
	for name, value := range wanted {
		if !reflect.DeepEqual(settings[name], value) {
			settings[name], changed = value, true
		}
	}
	if !changed {
		return nil
	}
	return c.api.Do(ctx, http.MethodPost, path, settings, nil)
}

func (c *Client) configureTasks(ctx context.Context) error {
	var tasks []struct {
		ID, Key  string
		Triggers []any
	}
	if err := c.api.Get(ctx, "/ScheduledTasks", &tasks); err != nil {
		return err
	}
	found := 0
	for _, task := range tasks {
		triggers, ours := taskTriggers[task.Key]
		if !ours {
			continue
		}
		found++
		if reflect.DeepEqual(task.Triggers, triggers) {
			continue
		}
		path := "/ScheduledTasks/" + task.ID + "/Triggers"
		if err := c.api.Do(ctx, http.MethodPost, path, triggers, nil); err != nil {
			return err
		}
	}
	if found != len(taskTriggers) {
		return fmt.Errorf("found %d of the %d tasks to change", found, len(taskTriggers))
	}
	return nil
}

type virtualFolder struct {
	Locations     []string
	RefreshStatus string
}

func (c *Client) virtualFolders(ctx context.Context) ([]virtualFolder, error) {
	var folders []virtualFolder
	err := c.api.Get(ctx, "/Library/VirtualFolders", &folders)
	return folders, err
}

func (c *Client) addLibraries(ctx context.Context, root string) error {
	folders, err := c.virtualFolders(ctx)
	if err != nil {
		return err
	}
	for _, l := range libraries {
		folder := path.Join(root, l.folder)
		exists := slices.ContainsFunc(folders, func(f virtualFolder) bool {
			return slices.Contains(f.Locations, folder)
		})
		if exists {
			continue
		}
		query := url.Values{
			"name": {l.name}, "collectionType": {l.kind}, "paths": {folder}, "refreshLibrary": {"true"},
		}
		endpoint := "/Library/VirtualFolders?" + query.Encode()
		body := map[string]any{"LibraryOptions": libraryOptions}
		if err := c.api.Do(ctx, http.MethodPost, endpoint, body, nil); err != nil {
			return fmt.Errorf("%s: %w", l.name, err)
		}
	}
	return nil
}
