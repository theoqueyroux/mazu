package servarr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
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
	sonarr := application("Sonarr", "http://sonarr:8989", sonarrKey)
	// Sonarr asks for anime in these alone, and many indexers list it among the other series.
	sonarr.fields["animeSyncCategories"] = []int{
		5000, 5010, 5020, 5030, 5040, 5045, 5050, 5070, 5090,
	}
	if err := p.ensure(ctx, sonarr); err != nil {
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

// magnetTimeout is long, as Prowlarr waits between requests to a site and may have to solve a
// challenge first.
const magnetTimeout = time.Minute

// Magnet asks the site of a release for its magnet link, which is empty if it has a file instead.
// Prowlarr notes it as a download in its history.
func (p *Prowlarr) Magnet(ctx context.Context, release Release) (string, error) {
	path, ok := strings.CutPrefix(release.DownloadURL, prowlarrAddress)
	if !ok {
		return "", errors.New("the release is not from Prowlarr")
	}
	ctx, cancel := context.WithTimeout(ctx, magnetTimeout)
	defer cancel()
	address := strings.TrimSuffix(p.api.BaseURL, "/api/v1") + path
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", errors.New("the link of the release is broken") // err repeats the key in it.
	}
	client := p.api.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	response, err := client.Do(request)
	if err != nil {
		return "", errors.New("prowlarr did not answer") // The same goes for this one.
	}
	response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("prowlarr has no link for the release: %d", response.StatusCode)
	}
	if link := response.Header.Get("Location"); strings.HasPrefix(link, "magnet:") {
		return link, nil
	}
	return "", nil
}
