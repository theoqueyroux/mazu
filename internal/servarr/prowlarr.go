package servarr

import (
	"context"
	"fmt"
)

// prowlarrAddress is how Sonarr and Radarr reach it.
const prowlarrAddress = "http://prowlarr:9696"

// Prowlarr manages the indexers that Sonarr and Radarr search.
type Prowlarr struct{ app }

// NewProwlarr returns a client for the Prowlarr at baseURL.
func NewProwlarr(baseURL, key string) *Prowlarr {
	return &Prowlarr{newApp(baseURL, "v1", key)}
}

// Configure sets up the login and keeps the indexers of Sonarr and Radarr equal to
// Prowlarr's. It is safe to repeat. Sonarr and Radarr must be awake: they connect back to
// Prowlarr to test it.
func (p *Prowlarr) Configure(ctx context.Context, login Login, sonarrKey, radarrKey string) error {
	if err := p.setLogin(ctx, login); err != nil {
		return fmt.Errorf("set the login: %w", err)
	}
	if err := p.ensure(ctx, application("Sonarr", "http://sonarr:8989", sonarrKey)); err != nil {
		return fmt.Errorf("connect to Sonarr: %w", err)
	}
	if err := p.ensure(ctx, application("Radarr", "http://radarr:7878", radarrKey)); err != nil {
		return fmt.Errorf("connect to Radarr: %w", err)
	}
	return nil
}

// SyncIndexers gives Sonarr and Radarr the indexers that changed while they were asleep.
// Prowlarr only does so by itself at the moment of the change.
func (p *Prowlarr) SyncIndexers(ctx context.Context) error {
	return p.runToEnd(ctx, "ApplicationIndexerSync", map[string]any{"forceSync": true})
}

func application(name, address, key string) provider {
	return provider{
		path:           "/applications",
		implementation: name,
		addressField:   "baseUrl",
		fields: map[string]any{
			"prowlarrUrl": prowlarrAddress,
			"baseUrl":     address,
			"apiKey":      key,
		},
		defaults: map[string]any{"name": name, "syncLevel": "fullSync"},
	}
}
