package bazarr

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
)

// TagPrefix starts the tags in Sonarr and Radarr that choose the subtitles of a title.
const TagPrefix = "subtitles-"

// Language is one that subtitles can be in.
type Language struct{ Name, code string }

// Languages are common ones that the sites mazu sets up have subtitles in.
var Languages = []Language{
	{"English", "en"}, {"Portuguese (Brazil)", "pb"}, {"Portuguese", "pt"}, {"Spanish", "es"},
	{"French", "fr"}, {"German", "de"}, {"Italian", "it"}, {"Dutch", "nl"}, {"Polish", "pl"},
	{"Russian", "ru"}, {"Turkish", "tr"}, {"Arabic", "ar"}, {"Japanese", "ja"}, {"Korean", "ko"},
}

// Tag is what a title needs to get subtitles in this language.
func (l Language) Tag() string { return TagPrefix + l.code }

// Offer makes Bazarr follow the tag of the language. It keeps every other profile.
func (b *Bazarr) Offer(ctx context.Context, language Language) error {
	var profiles []map[string]any
	if err := b.api.Get(ctx, "/system/languages/profiles", &profiles); err != nil {
		return err
	}
	highest := 0.0
	for _, profile := range profiles {
		if profile["tag"] == language.Tag() {
			return nil
		}
		id, _ := profile["profileId"].(float64)
		highest = max(highest, id)
	}
	var known []struct {
		Code    string `json:"code2"`
		Enabled bool
	}
	if err := b.api.Get(ctx, "/system/languages", &known); err != nil {
		return err
	}
	enabled := []string{language.code}
	for _, candidate := range known {
		if candidate.Enabled && !slices.Contains(enabled, candidate.Code) {
			enabled = append(enabled, candidate.Code)
		}
	}
	all, err := json.Marshal(append(profiles, language.profile(int(highest)+1)))
	if err != nil {
		return err
	}
	return b.post(ctx, "/system/settings", url.Values{
		"languages-enabled":                  enabled,
		"languages-profiles":                 {string(all)},
		"settings-general-movie_tag_enabled": {"true"},
		"settings-general-serie_tag_enabled": {"true"},
	})
}

// profile is what Bazarr's own settings page sends for a new one.
func (l Language) profile(id int) map[string]any {
	return map[string]any{
		"profileId": id, "name": l.Name + " (mazu)", "tag": l.Tag(),
		"cutoff": nil, "originalFormat": false,
		"mustContain": []string{}, "mustNotContain": []string{},
		"items": []map[string]any{{
			"id": 1, "language": l.code, "hi": "False", "forced": "False",
			"audio_exclude": "False", "audio_only_include": "False",
		}},
	}
}
