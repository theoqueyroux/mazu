package servarr

import (
	"context"
	"fmt"
)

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

func application(name, address, key string) provider {
	return provider{
		path:           "/applications",
		implementation: name,
		addressField:   "baseUrl",
		fields: map[string]any{
			"prowlarrUrl": "http://prowlarr:9696",
			"baseUrl":     address,
			"apiKey":      key,
		},
		defaults: map[string]any{"name": name, "syncLevel": "fullSync"},
	}
}
