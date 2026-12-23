package qbittorrent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ReplaceDomains changes which host names qBittorrent answers to: it refuses a request for any
// other one. It keeps the names the user added.
func (c *Client) ReplaceDomains(ctx context.Context, outdated, wanted []string) error {
	var preferences struct {
		Domains string `json:"web_ui_domain_list"`
	}
	if err := c.call(ctx, http.MethodGet, "app/preferences", nil, &preferences); err != nil {
		return err
	}
	current := strings.Split(preferences.Domains, ";")
	domains := slices.DeleteFunc(slices.Clone(current), func(domain string) bool {
		return slices.Contains(outdated, domain) && !slices.Contains(wanted, domain)
	})
	for _, domain := range wanted {
		if !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	if slices.Equal(domains, current) {
		return nil
	}
	preferences.Domains = strings.Join(domains, ";")
	content, err := json.Marshal(preferences)
	if err != nil {
		return err
	}
	form := url.Values{"json": {string(content)}}
	return c.call(ctx, http.MethodPost, "app/setPreferences", form, nil)
}
