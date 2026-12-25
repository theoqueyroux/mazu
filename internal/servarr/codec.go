package servarr

import (
	"context"
	"net/http"
	"regexp"
	"slices"
)

// codecs has how the names of releases tell each codec, as neither app does. Go and .NET read
// these expressions alike.
var codecs = map[string]string{
	X264: `[xh][ ._]?264|\bavc\b`,
	X265: `[xh][ ._]?265|hevc`,
}

// names reports whether the name of a release has the codec.
func (r Release) names(codec string) bool {
	return regexp.MustCompile("(?i)" + codecs[codec]).MatchString(string(r.Title))
}

// notBluray has the other sources, as names of releases tell them. Radarr and Sonarr guess one for
// a name without any, and "web" alone can be a word of the title.
var notBluray = regexp.MustCompile(`(?i)web[-_. ]?(dl|rip|mux)|[hps]dtv|tvrip|dvd|\bdsr\b` +
	`|(\d{3,4}p|amzn|nf|dsnp|hmax|atvp)[-_. ]web\b` +
	`|\bweb[-_. ](\d{3,4}p|[xh][ .]?26|avc|hevc|ddp?\d)`)

// Codec returns X264 or X265, or nothing if the name does not tell which of them it is.
func (r Release) Codec() string {
	switch x264, x265 := r.names(X264), r.names(X265); {
	case x264 && !x265:
		return X264
	case x265 && !x264:
		return X265
	default:
		return ""
	}
}

// Source returns Bluray or NoBluray, or nothing if the name does not tell.
func (r Release) Source() string {
	switch {
	case isBluray(r.Quality.Source):
		return Bluray
	case notBluray.MatchString(string(r.Title)):
		return NoBluray
	default:
		return ""
	}
}

func formatName(codec string) string { return codec + profileSuffix }

// addFormat creates the custom format that lets a profile tell the codec, unless it is there. The
// app adds it to every profile, where it counts for nothing until require.
func (l *library) addFormat(ctx context.Context, codec string) error {
	var formats []struct{ Name string }
	if err := l.api.Get(ctx, "/customformat", &formats); err != nil {
		return err
	}
	if slices.ContainsFunc(formats, func(f struct{ Name string }) bool {
		return f.Name == formatName(codec)
	}) {
		return nil
	}
	return l.api.Do(ctx, http.MethodPost, "/customformat", map[string]any{
		"name": formatName(codec),
		"specifications": []map[string]any{{
			"name": codec, "implementation": "ReleaseTitleSpecification", "required": true,
			"fields": []map[string]any{{"name": "value", "value": codecs[codec]}},
		}},
	}, nil)
}

// require makes a profile refuse every release without the custom format.
func (q qualityProfile) require(format string) {
	entries, _ := q["formatItems"].([]any)
	for _, candidate := range entries {
		if entry, _ := candidate.(map[string]any); entry["name"] == format {
			entry["score"], q["minFormatScore"] = 1, 1
		}
	}
}
