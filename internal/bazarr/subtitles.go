package bazarr

import (
	"context"
	"maps"
	"net/url"
)

// englishProfile is the JSON that Bazarr's own settings page sends for a new profile.
const englishProfile = `[{
	"profileId": 1, "name": "English", "cutoff": null, "originalFormat": false,
	"mustContain": [], "mustNotContain": [], "items": [{
		"id": 1, "language": "en", "hi": "False", "forced": "False",
		"audio_exclude": "False", "audio_only_include": "False"
	}]
}]`

// defaultSubtitles looks for English subtitles for everything, on one site for films and
// one for episodes. Both work without an account.
var defaultSubtitles = url.Values{
	"languages-enabled":                      {"en"},
	"languages-profiles":                     {englishProfile},
	"settings-general-serie_default_enabled": {"true"},
	"settings-general-serie_default_profile": {"1"},
	"settings-general-movie_default_enabled": {"true"},
	"settings-general-movie_default_profile": {"1"},
	"settings-general-enabled_providers":     {"yifysubtitles", "subvault"},
}

// addSubtitleDefaults leaves settings alone once Bazarr has a language profile, because
// from then on languages and providers are the user's choice.
func (b *Bazarr) addSubtitleDefaults(ctx context.Context, settings url.Values) error {
	var profiles []struct{}
	if err := b.api.Get(ctx, "/system/languages/profiles", &profiles); err != nil {
		return err
	}
	if len(profiles) == 0 {
		maps.Copy(settings, defaultSubtitles)
	}
	return nil
}
