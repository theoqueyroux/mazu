package servarr

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultResolution applies to a title until the user chooses for it.
	DefaultResolution = 1080

	minResolution = 720
	maxResolution = 2160
	filmMinutes   = 120
	bytesPerMiB   = 1 << 20
	profileSuffix = " (mazu)"
	// choiceProfile is only for searches whose result the user chooses from.
	choiceProfile = "mazu: any quality"

	// NoBluray is what the user can say about where a release comes from: copies of discs often are
	// the largest ones. X264 and X265 are the codecs they can ask for. Any takes both back.
	Any      = "Any"
	NoBluray = "No Blu-ray"
	Bluray   = "Blu-ray" // Only what a release is; nobody can ask for it.
	X264     = "x264"
	X265     = "x265"
	noBluray = "no Blu-ray" // In the names of qualities and profiles.
)

// resolutions has one profile each. The best one wanted names it; lower ones are taken when that
// is missing.
var resolutions = []int{minResolution, DefaultResolution, maxResolution}

// Choice is what the user took for one title. Empty fields are open.
type Choice struct {
	Resolution       int
	Audio, Subtitles string
	Source, Codec    string `json:"-"` // Never saved: the next title must not inherit them.
}

// Quality names the resolution, with the source and the codec if not every one will do.
func (c Choice) Quality() string {
	return strings.Join(append([]string{ResolutionName(c.Resolution)}, c.Limits()...), ", ")
}

// Limits names what a release must be besides its resolution.
func (c Choice) Limits() []string {
	var limits []string
	if c.Source == NoBluray {
		limits = append(limits, noBluray)
	}
	if codecs[c.Codec] != "" {
		limits = append(limits, c.Codec)
	}
	return limits
}

// Allows reports whether a release is within the limits.
func (c Choice) Allows(release Release) bool {
	return (c.Source != NoBluray || !isBluray(release.Quality.Source)) &&
		(codecs[c.Codec] == "" || release.names(c.Codec))
}

// maxGigabytes stops absurd sizes, not a choice: a 4K film that is no copy of a disc is rarely
// larger. It is for two hours; other films and episodes get their share by length.
func maxGigabytes(resolution int) int64 {
	if resolution > DefaultResolution {
		return 60
	}
	return 15
}

// ResolutionName is the usual name of a resolution.
func ResolutionName(resolution int) string {
	if resolution == 2160 {
		return "4K"
	}
	return fmt.Sprintf("%dp", resolution)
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

// ParseSource reads Any or NoBluray, however Blu-ray is spelled.
func ParseSource(text string) (string, bool) {
	switch strings.NewReplacer(" ", "", "-", "").Replace(strings.ToLower(text)) {
	case "any":
		return Any, true
	case "nobluray", "withoutbluray":
		return NoBluray, true
	default:
		return "", false
	}
}

// ParseCodec reads Any, or a codec by any of its names.
func ParseCodec(text string) (string, bool) {
	switch strings.NewReplacer(" ", "", ".", "").Replace(strings.ToLower(text)) {
	case "any":
		return Any, true
	case "x264", "h264", "avc":
		return X264, true
	case "x265", "h265", "hevc":
		return X265, true
	default:
		return "", false
	}
}

// AddProfiles creates the profiles that are missing, and limits the sizes along with the first.
// After that it leaves what the user changed, unless overwrite is set.
func (r *Radarr) AddProfiles(ctx context.Context, overwrite bool) error {
	profiles, err := r.profiles(ctx)
	if err != nil {
		return err
	}
	if overwrite {
		// Versions before set one limit for every quality here.
		err := r.merge(ctx, "/config/indexer/1", map[string]any{"maximumSize": 0})
		if err != nil {
			return err
		}
	}
	if overwrite || !slices.ContainsFunc(profiles, qualityProfile.isOurs) {
		if err := r.limitSizes(ctx); err != nil {
			return err
		}
	}
	return r.saveProfiles(ctx, overwrite)
}

// limitSizes is for Radarr, which keeps the sizes for all profiles in one place.
func (r *Radarr) limitSizes(ctx context.Context) error {
	var definitions []map[string]any
	if err := r.api.Get(ctx, "/qualitydefinition", &definitions); err != nil {
		return err
	}
	for _, definition := range definitions {
		if quality, _ := definition["quality"].(map[string]any); wanted(quality, maxResolution) {
			limitSize(definition, quality)
		}
	}
	return r.api.Do(ctx, http.MethodPut, "/qualitydefinition/update", definitions, nil)
}

// AddProfiles is the same for Sonarr, whose profiles hold the sizes.
func (s *Sonarr) AddProfiles(ctx context.Context, overwrite bool) error {
	return s.saveProfiles(ctx, overwrite)
}

// NewTitleProfile returns the profile for a title that the user has not chosen a quality for.
func (l *library) NewTitleProfile(ctx context.Context) (int, error) {
	return l.profileFor(ctx, Choice{Resolution: DefaultResolution})
}

// profileFor returns the ID of the profile for a quality, and creates it if it is missing.
func (l *library) profileFor(ctx context.Context, wanted Choice) (int, error) {
	name := wanted.Quality() + profileSuffix
	profile, err := l.findProfile(ctx, name)
	if err == nil && profile == nil && codecs[wanted.Codec] != "" {
		err = l.addFormat(ctx, wanted.Codec)
	}
	if err == nil && profile == nil {
		profile, err = l.saveProfile(ctx, nil, name, wanted)
	}
	return profile.id(), err
}

// SetQuality makes the app keep to a resolution, source and codec for a title. That starts
// no download. It ignores a resolution that has no profile, such as that of an old recording.
func (l *library) SetQuality(ctx context.Context, titleID int, wanted Choice) error {
	if !slices.Contains(resolutions, wanted.Resolution) {
		return nil
	}
	id, err := l.profileFor(ctx, wanted)
	if err != nil {
		return err
	}
	return l.setProfile(ctx, []int{titleID}, id)
}

// Quality returns the resolution, source and codec that a title keeps to, or nothing if its profile
// is not one of mazu's.
func (l *library) Quality(ctx context.Context, titleID int) (kept Choice, err error) {
	id, err := l.titleProfile(ctx, titleID)
	if err != nil {
		return kept, err
	}
	profiles, err := l.profiles(ctx)
	for _, profile := range profiles {
		if name, ours := strings.CutSuffix(profile.name(), profileSuffix); ours && profile.id() == id {
			parts := strings.Split(name, ", ")
			kept.Resolution, _ = ParseResolution(parts[0])
			for _, limit := range parts[1:] {
				if limit == noBluray {
					kept.Source = NoBluray
				} else {
					kept.Codec = limit
				}
			}
			return kept, nil
		}
	}
	return kept, err
}

func (l *library) setProfile(ctx context.Context, titles []int, id int) error {
	return l.api.Do(ctx, http.MethodPut, l.titles+"/editor",
		map[string]any{l.titleID + "s": titles, "qualityProfileId": id}, nil)
}

const restoreTimeout = 30 * time.Second

// AcceptAnyQuality makes the app rate every quality within the size limit for this title until
// restore is called. It does nothing if the user deleted that profile.
func (l *library) AcceptAnyQuality(
	ctx context.Context, titleID int,
) (restore func() error, err error) {
	choice, err := l.findProfile(ctx, choiceProfile)
	if err != nil {
		return nil, err
	}
	if choice == nil {
		return func() error { return nil }, nil
	}
	previous, err := l.titleProfile(ctx, titleID)
	if err != nil {
		return nil, err
	}
	restore = func() error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreTimeout)
		defer cancel()
		return l.setProfile(ctx, []int{titleID}, previous)
	}
	return restore, l.setProfile(ctx, []int{titleID}, choice.id())
}

// titleProfile returns the profile of a title, or the one for new titles if a search that was cut
// off left it with the one that accepts everything.
func (l *library) titleProfile(ctx context.Context, titleID int) (int, error) {
	var title struct{ QualityProfileID int }
	if err := l.api.Get(ctx, l.titles+"/"+strconv.Itoa(titleID), &title); err != nil {
		return 0, err
	}
	choice, err := l.findProfile(ctx, choiceProfile)
	if err != nil {
		return 0, err
	}
	if choice != nil && title.QualityProfileID == choice.id() {
		return l.NewTitleProfile(ctx)
	}
	return title.QualityProfileID, nil
}

// qualityProfile is a profile as the app stores it, with settings mazu ignores.
type qualityProfile map[string]any

func (q qualityProfile) id() int {
	id, _ := q["id"].(float64)
	return int(id)
}

func (q qualityProfile) name() string {
	name, _ := q["name"].(string)
	return name
}

func (q qualityProfile) isOurs() bool {
	return q.name() == choiceProfile || strings.HasSuffix(q.name(), profileSuffix)
}

func (l *library) profiles(ctx context.Context) ([]qualityProfile, error) {
	var profiles []qualityProfile
	err := l.api.Get(ctx, "/qualityprofile", &profiles)
	return profiles, err
}

// findProfile returns nil if there is none.
func (l *library) findProfile(ctx context.Context, name string) (qualityProfile, error) {
	profiles, err := l.profiles(ctx)
	for _, profile := range profiles {
		if profile.name() == name {
			return profile, nil
		}
	}
	return nil, err
}

// saveProfiles creates those that are missing, and changes the others only with overwrite.
func (l *library) saveProfiles(ctx context.Context, overwrite bool) error {
	save := func(name string, resolution int) error {
		current, err := l.findProfile(ctx, name)
		if err != nil || current != nil && !overwrite {
			return err
		}
		_, err = l.saveProfile(ctx, current, name, Choice{Resolution: resolution})
		return err
	}
	for _, resolution := range resolutions {
		if err := save(ResolutionName(resolution)+profileSuffix, resolution); err != nil {
			return err
		}
	}
	return save(choiceProfile, maxResolution)
}

// saveProfile creates a profile if current is nil.
func (l *library) saveProfile(
	ctx context.Context, current qualityProfile, name string, wanted Choice,
) (saved qualityProfile, err error) {
	method, path := http.MethodPut, "/qualityprofile/"+strconv.Itoa(current.id())
	if current == nil {
		method, path = http.MethodPost, "/qualityprofile"
		if err := l.api.Get(ctx, "/qualityprofile/schema", &current); err != nil {
			return nil, err
		}
	}
	current["name"] = name
	current.allow(wanted)
	if codecs[wanted.Codec] != "" {
		current.require(formatName(wanted.Codec))
	}
	err = l.api.Do(ctx, method, path, current, &saved)
	return saved, err
}

// allow lists run from the worst quality to the best, so the last one allowed is the goal.
func (q qualityProfile) allow(choice Choice) {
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
			source, _ := quality["source"].(string)
			allowed := wanted(quality, choice.Resolution) &&
				(choice.Source != NoBluray || !isBluray(source))
			item["allowed"] = allowed
			if !allowed {
				continue
			}
			// Only Sonarr has sizes here. Its own absolute limit would refuse whole seasons.
			if _, ok := item["minSize"]; ok {
				limitSize(item, quality)
			}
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
func wanted(quality map[string]any, best int) bool {
	resolution, _ := quality["resolution"].(float64)
	modifier, _ := quality["modifier"].(string)
	source, _ := quality["source"].(string)
	return resolution >= minResolution && int(resolution) <= best &&
		(modifier == "" || modifier == "none") && !strings.HasSuffix(source, "Raw")
}

// limitSize sets the sizes of a quality, which are in MiB for each minute.
func limitSize(sizes, quality map[string]any) {
	resolution, _ := quality["resolution"].(float64)
	limit := float64(maxGigabytes(int(resolution)) * 1e9 / bytesPerMiB / filmMinutes)
	smallest, _ := sizes["minSize"].(float64)
	sizes["maxSize"] = limit
	sizes["minSize"] = min(smallest, limit/2)
	sizes["preferredSize"] = min(95, limit)
}
