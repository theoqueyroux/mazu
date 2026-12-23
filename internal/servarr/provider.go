package servarr

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
)

// provider is an entry that points at another program: a download client, a connection
// or an application that Prowlarr feeds.
type provider struct {
	path           string
	implementation string
	addressField   string         // Tells mazu's entry from the ones the user added.
	fields         map[string]any // Kept up to date.
	defaults       map[string]any // Set on creation, then left to the user.
}

// providerEntry is a provider as the app stores it, with settings mazu ignores.
type providerEntry map[string]any

// Indexers counts the enabled ones. Those of Sonarr and Radarr come from Prowlarr.
func (a *app) Indexers(ctx context.Context) (int, error) {
	var entries []struct{ Enable, EnableInteractiveSearch bool }
	if err := a.api.Get(ctx, "/indexer", &entries); err != nil {
		return 0, err
	}
	enabled := 0
	for _, entry := range entries {
		if entry.Enable || entry.EnableInteractiveSearch {
			enabled++
		}
	}
	return enabled, nil
}

// has reports whether mazu's entry exists.
func (a *app) has(ctx context.Context, p provider) (bool, error) {
	var existing []providerEntry
	err := a.api.Get(ctx, p.path, &existing)
	return slices.ContainsFunc(existing, p.matches), err
}

func (p provider) matches(entry providerEntry) bool {
	return entry["implementation"] == p.implementation &&
		entry.field(p.addressField)["value"] == p.fields[p.addressField]
}

// ensure creates the provider or updates its fields. The app tests what changes before it
// saves, so the program that the provider points at must be awake.
func (a *app) ensure(ctx context.Context, p provider) error {
	var existing, templates []providerEntry
	if err := a.api.Get(ctx, p.path, &existing); err != nil {
		return err
	}
	for _, entry := range existing {
		if p.matches(entry) {
			entry.setFields(p.fields)
			return a.api.Do(ctx, http.MethodPut, fmt.Sprint(p.path, "/", entry["id"]), entry, nil)
		}
	}
	if err := a.api.Get(ctx, p.path+"/schema", &templates); err != nil {
		return err
	}
	for _, entry := range templates {
		if entry["implementation"] == p.implementation {
			entry.setFields(p.fields)
			maps.Copy(entry, p.defaults)
			return a.api.Do(ctx, http.MethodPost, p.path, entry, nil)
		}
	}
	return fmt.Errorf("%s: no support for %s", p.path, p.implementation)
}

func (e providerEntry) setFields(values map[string]any) {
	for name, value := range values {
		e.field(name)["value"] = value
	}
}

// field returns the named field, or an empty one when the provider does not have it.
func (e providerEntry) field(name string) map[string]any {
	for _, field := range e.allFields() {
		if field["name"] == name {
			return field
		}
	}
	return map[string]any{}
}

func (e providerEntry) allFields() []map[string]any {
	candidates, _ := e["fields"].([]any)
	var fields []map[string]any
	for _, candidate := range candidates {
		if field, ok := candidate.(map[string]any); ok {
			fields = append(fields, field)
		}
	}
	return fields
}
