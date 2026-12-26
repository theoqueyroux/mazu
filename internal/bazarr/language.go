package bazarr

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// TagPrefix starts the tags in Sonarr and Radarr that choose the subtitles of a title.
const TagPrefix = "subtitles-"

// Language is one that subtitles can be in.
type Language struct{ Name, code string }

// Languages are common ones that the sites mazu sets up have subtitles in.
var Languages = []Language{
	{"English", "en"}, {"Portuguese (Brazil)", "pb"}, {"Portuguese (Portugal)", "pt"},
	{"Spanish", "es"}, {"French", "fr"}, {"German", "de"}, {"Italian", "it"}, {"Dutch", "nl"},
	{"Polish", "pl"}, {"Russian", "ru"}, {"Turkish", "tr"}, {"Arabic", "ar"}, {"Japanese", "ja"},
	{"Korean", "ko"},
}

// usualPortuguese is what most people who say only "Portuguese" speak. To Bazarr that name is the
// one of Portugal.
const usualPortuguese = "Portuguese (Brazil)"

// Set is the languages that a title gets subtitles in, each once and in the order of Languages.
type Set []Language

func newSet(languages []Language) Set {
	place := func(l Language) int {
		if at := slices.Index(Languages, l); at >= 0 {
			return at
		}
		return len(Languages)
	}
	set := slices.Clone(languages)
	slices.SortFunc(set, func(a, b Language) int {
		return cmp.Or(place(a)-place(b), strings.Compare(a.code, b.code))
	})
	return slices.Compact(set)
}

// byCode also names a language that only the user added to Bazarr.
func byCode(code string) Language {
	for _, language := range Languages {
		if language.code == code {
			return language
		}
	}
	return Language{code, code}
}

// Parse reads names such as "English and Portuguese". It returns nothing if it does not know one.
func Parse(text string) Set {
	var found []Language
	for name := range strings.SplitSeq(strings.ReplaceAll(text, " and ", ","), ",") {
		name = strings.TrimSpace(name)
		if strings.EqualFold(name, "Portuguese") {
			name = usualPortuguese
		}
		at := slices.IndexFunc(Languages, func(l Language) bool {
			return strings.EqualFold(l.Name, name)
		})
		if at < 0 {
			return nil
		}
		found = append(found, Languages[at])
	}
	return newSet(found)
}

// ParseTag reads what Tag returns.
func ParseTag(tag string) Set {
	var found []Language
	for code := range strings.SplitSeq(strings.TrimPrefix(tag, TagPrefix), "-") {
		found = append(found, byCode(code))
	}
	return newSet(found)
}

// String joins the names in a way that Parse reads.
func (s Set) String() string {
	names := make([]string, len(s))
	for i, language := range s {
		names[i] = language.Name
	}
	return strings.Join(names, ", ")
}

// Tag is what a title needs to get subtitles in all of the languages. Bazarr follows only one tag
// of each title, so every set has its own.
func (s Set) Tag() string { return TagPrefix + strings.Join(s.codes(), "-") }

func (s Set) codes() []string {
	codes := make([]string, len(s))
	for i, language := range s {
		codes[i] = language.code
	}
	return codes
}

// With returns the languages of both sets.
func (s Set) With(others Set) Set { return newSet(slices.Concat(s, others)) }

// Without returns the languages of s that others lacks.
func (s Set) Without(others Set) Set {
	return slices.DeleteFunc(slices.Clone(s), func(l Language) bool {
		return slices.Contains(others, l)
	})
}

// profile is a list of languages in Bazarr, with whatever else belongs to it.
type profile map[string]any

func (p profile) id() int {
	id, _ := p["profileId"].(float64)
	return int(id)
}

func (b *Bazarr) profiles(ctx context.Context) ([]profile, error) {
	var profiles []profile
	err := b.api.Get(ctx, "/system/languages/profiles", &profiles)
	return profiles, err
}

// Offer makes Bazarr follow the tag of the languages and returns the ID of their profile. It keeps
// every other profile.
func (b *Bazarr) Offer(ctx context.Context, languages Set) (profileID int, err error) {
	profiles, err := b.profiles(ctx)
	if err != nil {
		return 0, err
	}
	highest := 0
	for _, profile := range profiles {
		if profile["tag"] == languages.Tag() {
			return profile.id(), nil
		}
		highest = max(highest, profile.id())
	}
	var known []struct {
		Code    string `json:"code2"`
		Enabled bool
	}
	if err := b.api.Get(ctx, "/system/languages", &known); err != nil {
		return 0, err
	}
	enabled := languages.codes()
	for _, candidate := range known {
		if candidate.Enabled && !slices.Contains(enabled, candidate.Code) {
			enabled = append(enabled, candidate.Code)
		}
	}
	created := highest + 1
	all, err := json.Marshal(append(profiles, languages.profile(created)))
	if err != nil {
		return 0, err
	}
	return created, b.post(ctx, "/system/settings", url.Values{
		"languages-enabled":                  enabled,
		"languages-profiles":                 {string(all)},
		"settings-general-movie_tag_enabled": {"true"},
		"settings-general-serie_tag_enabled": {"true"},
	})
}

// profile is what Bazarr's own settings page sends for a new one. Without a cutoff, Bazarr looks
// for every language in it.
func (s Set) profile(id int) profile {
	items := make([]map[string]any, len(s))
	for i, language := range s {
		items[i] = map[string]any{
			"id": i + 1, "language": language.code, "hi": "False", "forced": "False",
			"audio_exclude": "False", "audio_only_include": "False",
		}
	}
	return profile{
		"profileId": id, "name": s.String() + " (mazu)", "tag": s.Tag(),
		"cutoff": nil, "originalFormat": false,
		"mustContain": []string{}, "mustNotContain": []string{}, "items": items,
	}
}

// Library is the part of Bazarr that follows Radarr or Sonarr.
type Library struct{ path, videos, idField, videoField, defaults string }

var (
	Films = Library{"/movies", "/movies", "radarrid", "radarrid", "movie_default_"}
	Shows = Library{"/series", "/episodes", "seriesid", "episodeid", "serie_default_"}
)

// Languages returns what a title gets subtitles in, and whether Bazarr knows the title already.
// Until then it is what every new title gets. The ID is that of Radarr or Sonarr.
func (b *Bazarr) Languages(
	ctx context.Context, library Library, titleID int,
) (languages Set, known bool, err error) {
	var titles struct {
		Data []struct {
			ProfileID int `json:"profileId"`
		}
	}
	path := fmt.Sprintf("%s?%s[]=%d", library.path, library.idField, titleID)
	if err := b.api.Get(ctx, path, &titles); err != nil {
		return nil, false, err
	}
	id := 0
	if known = len(titles.Data) > 0; known {
		id = titles.Data[0].ProfileID
	} else if id, err = b.defaultProfile(ctx, library); err != nil {
		return nil, false, err
	}
	profiles, err := b.profiles(ctx)
	for _, profile := range profiles {
		if profile.id() == id {
			return profile.languages(), known, nil
		}
	}
	return nil, known, err
}

func (p profile) languages() Set {
	items, _ := p["items"].([]any)
	var found []Language
	for _, item := range items {
		fields, _ := item.(map[string]any)
		if code, ok := fields["language"].(string); ok {
			found = append(found, byCode(code))
		}
	}
	return newSet(found)
}

// defaultProfile is zero if new titles get no subtitles.
func (b *Bazarr) defaultProfile(ctx context.Context, library Library) (int, error) {
	var settings struct{ General map[string]any }
	if err := b.api.Get(ctx, "/system/settings", &settings); err != nil {
		return 0, err
	}
	if settings.General[library.defaults+"enabled"] != true {
		return 0, nil
	}
	// It is a number or a text, and empty without a profile.
	id, _ := strconv.Atoi(fmt.Sprint(settings.General[library.defaults+"profile"]))
	return id, nil
}

// Assign gives a title the profile now. The tag alone does it only for titles that Bazarr does not
// know yet: for others it changes the profile, but not the list of what is missing.
func (b *Bazarr) Assign(ctx context.Context, library Library, titleID, profileID int) error {
	return b.assign(ctx, library, titleID, strconv.Itoa(profileID))
}

// AssignDefault gives a title the profile of new ones, or none if they get no subtitles.
func (b *Bazarr) AssignDefault(ctx context.Context, library Library, titleID int) error {
	id, err := b.defaultProfile(ctx, library)
	if err != nil {
		return err
	}
	if id == 0 {
		return b.assign(ctx, library, titleID, "null")
	}
	return b.Assign(ctx, library, titleID, id)
}

func (b *Bazarr) assign(ctx context.Context, library Library, titleID int, profile string) error {
	return b.post(ctx, library.path, url.Values{
		library.idField: {strconv.Itoa(titleID)}, "profileid": {profile},
	})
}
