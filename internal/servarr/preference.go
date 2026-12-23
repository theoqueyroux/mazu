package servarr

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Preference is what Radarr and Sonarr may pick by themselves.
type Preference struct {
	// Resolution is the best one wanted; lower ones are taken when it is missing.
	Resolution int
	// MaxGigabytes is for a film of two hours. Episodes get their share by length.
	MaxGigabytes int
}

// DefaultPreference applies until the user chooses.
var DefaultPreference = Preference{Resolution: 1080, MaxGigabytes: 15}

const (
	minResolution  = 720
	minGigabytes   = 1
	maxGigabytes   = 100
	filmMinutes    = 120
	bytesPerMiB    = 1 << 20
	profileSuffix  = " (pira)"
	indexerOptions = "/config/indexer/1"
)

// Check refuses values that no service could follow.
func (p Preference) Check() error {
	if !slices.Contains([]int{720, 1080, 2160}, p.Resolution) {
		return fmt.Errorf("the quality can be 720p, 1080p or 4K")
	}
	if p.MaxGigabytes < minGigabytes || p.MaxGigabytes > maxGigabytes {
		return fmt.Errorf("the size limit can be %d to %d GB", minGigabytes, maxGigabytes)
	}
	return nil
}

// Quality is the usual name of the resolution.
func (p Preference) Quality() string {
	if p.Resolution == 2160 {
		return "4K"
	}
	return fmt.Sprintf("%dp", p.Resolution)
}

func (p Preference) String() string {
	return fmt.Sprintf("up to %s and %d GB per film", p.Quality(), p.MaxGigabytes)
}

// ParseResolution reads "720p", "1080p", "2160p" or "4K".
func ParseResolution(text string) (int, bool) {
	switch strings.ToLower(text) {
	case "720p":
		return 720, true
	case "1080p":
		return 1080, true
	case "4k", "2160p":
		return 2160, true
	default:
		return 0, false
	}
}

// MaxBytes is the limit for one film.
func (p Preference) MaxBytes() int64 { return int64(p.MaxGigabytes) * 1e9 }

// Prefer makes Radarr follow p for the titles that use pira's profile. The size limit holds for
// all.
func (r *Radarr) Prefer(ctx context.Context, p Preference) error {
	limit := map[string]any{"maximumSize": p.MaxBytes() / bytesPerMiB}
	if err := r.merge(ctx, indexerOptions, limit); err != nil {
		return err
	}
	return r.saveProfile(ctx, p)
}

// AddPreference is Prefer for the first time only: it leaves what the user changed since.
func (r *Radarr) AddPreference(ctx context.Context, p Preference) error {
	if profile, err := r.ownProfile(ctx); err != nil || profile != nil {
		return err
	}
	var options struct{ MaximumSize int }
	if err := r.api.Get(ctx, indexerOptions, &options); err != nil {
		return err
	}
	if options.MaximumSize > 0 {
		return r.saveProfile(ctx, p)
	}
	return r.Prefer(ctx, p)
}

// Prefer makes Sonarr follow p for the titles that use pira's profile.
func (s *Sonarr) Prefer(ctx context.Context, p Preference) error {
	return s.saveProfile(ctx, p)
}

// AddPreference is Prefer for the first time only: it leaves what the user changed since.
func (s *Sonarr) AddPreference(ctx context.Context, p Preference) error {
	if profile, err := s.ownProfile(ctx); err != nil || profile != nil {
		return err
	}
	return s.saveProfile(ctx, p)
}

// NewTitleProfile returns the profile for a new title: pira's, unless the user deleted it.
func (l *library) NewTitleProfile(ctx context.Context) (int, error) {
	var profiles []struct {
		ID   int
		Name string
	}
	if err := l.api.Get(ctx, "/qualityprofile", &profiles); err != nil {
		return 0, err
	}
	for _, profile := range profiles {
		if strings.HasSuffix(profile.Name, profileSuffix) {
			return profile.ID, nil
		}
	}
	if len(profiles) == 0 {
		return 0, fmt.Errorf("no quality profile exists")
	}
	return profiles[0].ID, nil
}

// OtherTitles lists the titles in the library that do not use pira's profile.
func (l *library) OtherTitles(ctx context.Context) ([]int, error) {
	own, err := l.NewTitleProfile(ctx)
	if err != nil {
		return nil, err
	}
	var titles []struct{ ID, QualityProfileID int }
	if err := l.api.Get(ctx, l.titles, &titles); err != nil {
		return nil, err
	}
	var others []int
	for _, title := range titles {
		if title.QualityProfileID != own {
			others = append(others, title.ID)
		}
	}
	return others, nil
}

// MoveTitles gives pira's profile to titles. That starts no download.
func (l *library) MoveTitles(ctx context.Context, titles []int) error {
	if len(titles) == 0 {
		return nil
	}
	own, err := l.NewTitleProfile(ctx)
	if err != nil {
		return err
	}
	return l.api.Do(ctx, http.MethodPut, l.titles+"/editor",
		map[string]any{l.titleID + "s": titles, "qualityProfileId": own}, nil)
}

// qualityProfile is a profile as the app stores it, with settings pira ignores.
type qualityProfile map[string]any

func (l *library) ownProfile(ctx context.Context) (qualityProfile, error) {
	var profiles []qualityProfile
	if err := l.api.Get(ctx, "/qualityprofile", &profiles); err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		if name, _ := profile["name"].(string); strings.HasSuffix(name, profileSuffix) {
			return profile, nil
		}
	}
	return nil, nil
}

// saveProfile creates or changes pira's profile. Its name starts with a digit, so the pages for
// new titles, which sort by name, propose it first.
func (l *library) saveProfile(ctx context.Context, p Preference) error {
	profile, err := l.ownProfile(ctx)
	if err != nil {
		return err
	}
	method, path := http.MethodPost, "/qualityprofile"
	if profile != nil {
		method = http.MethodPut
		path += "/" + strconv.Itoa(int(profile["id"].(float64)))
	} else if err := l.api.Get(ctx, "/qualityprofile/schema", &profile); err != nil {
		return err
	}
	profile["name"] = p.Quality() + profileSuffix
	profile.allow(p)
	return l.api.Do(ctx, method, path, profile, nil)
}

// allow lists run from the worst quality to the best, so the last one allowed is the goal.
func (q qualityProfile) allow(p Preference) {
	entries, _ := q["items"].([]any)
	for _, candidate := range entries {
		entry, _ := candidate.(map[string]any)
		id, qualities := entry["id"], []any{entry}
		if children, _ := entry["items"].([]any); len(children) > 0 {
			qualities = children
		}
		entry["allowed"] = false
		for _, child := range qualities {
			item, _ := child.(map[string]any)
			quality, _ := item["quality"].(map[string]any)
			allowed := wanted(quality, p)
			item["allowed"] = allowed
			if !allowed {
				continue
			}
			limitSize(item, p)
			entry["allowed"] = true
			if id == nil {
				id = quality["id"]
			}
			q["cutoff"] = id
		}
	}
}

// wanted leaves out cinema recordings, which have no resolution, and untouched copies of discs
// and broadcasts, which are huge: Radarr marks those with a modifier, Sonarr with the source.
func wanted(quality map[string]any, p Preference) bool {
	resolution, _ := quality["resolution"].(float64)
	modifier, _ := quality["modifier"].(string)
	source, _ := quality["source"].(string)
	return resolution >= minResolution && int(resolution) <= p.Resolution &&
		(modifier == "" || modifier == "none") && !strings.HasSuffix(source, "Raw")
}

// limitSize only concerns Sonarr, which keeps sizes in the profile, in MiB for each minute.
// Its own absolute limit would refuse whole seasons.
func limitSize(item map[string]any, p Preference) {
	smallest, ok := item["minSize"].(float64)
	if !ok {
		return
	}
	limit := float64(p.MaxBytes() / bytesPerMiB / filmMinutes)
	item["maxSize"] = limit
	item["minSize"] = min(smallest, limit/2)
	item["preferredSize"] = min(95, limit)
}
