// Package bazarr configures Bazarr, which adds subtitles to what Sonarr and Radarr import.
package bazarr

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/theoqueyroux/projpira/internal/activity"
	"github.com/theoqueyroux/projpira/internal/api"
)

// Bazarr calls the API of one Bazarr.
type Bazarr struct{ api api.Client }

// New returns a client for the Bazarr at baseURL.
func New(baseURL, key string) *Bazarr {
	return &Bazarr{api.Client{
		BaseURL: baseURL + "/api",
		Header:  http.Header{"X-Api-Key": {key}},
	}}
}

// Setup is the login of Bazarr and the keys of the services it follows.
type Setup struct {
	Username, Password   string
	SonarrKey, RadarrKey string
}

// Configure sets up the login, the connections to Sonarr and Radarr and, the first time, what
// subtitles to look for. It is safe to repeat. No other service has to be awake, but Bazarr
// learns about films and episodes only while Sonarr and Radarr are.
func (b *Bazarr) Configure(ctx context.Context, setup Setup) error {
	settings := url.Values{
		"settings-auth-type":          {"form"},
		"settings-general-use_sonarr": {"true"},
		"settings-sonarr-ip":          {"sonarr"},
		"settings-sonarr-port":        {"8989"},
		"settings-sonarr-apikey":      {setup.SonarrKey},
		"settings-general-use_radarr": {"true"},
		"settings-radarr-ip":          {"radarr"},
		"settings-radarr-port":        {"7878"},
		"settings-radarr-apikey":      {setup.RadarrKey},
	}
	// Setting the same password again would log everybody out.
	if err := b.login(ctx, setup); err != nil {
		settings.Set("settings-auth-username", setup.Username)
		settings.Set("settings-auth-password", setup.Password)
	}
	if err := b.addSubtitleDefaults(ctx, settings); err != nil {
		return fmt.Errorf("read the languages of Bazarr: %w", err)
	}
	if err := b.post(ctx, "/system/settings", settings); err != nil {
		return fmt.Errorf("save the settings of Bazarr: %w", err)
	}
	return nil
}

func (b *Bazarr) login(ctx context.Context, setup Setup) error {
	return b.post(ctx, "/system/account", url.Values{
		"action":   {"login"},
		"username": {setup.Username},
		"password": {setup.Password},
	})
}

// post sends a form, the only body that Bazarr accepts.
func (b *Bazarr) post(ctx context.Context, path string, form url.Values) error {
	body := strings.NewReader(form.Encode())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, b.api.BaseURL+path, body)
	if err != nil {
		return err
	}
	request.Header = b.api.Header.Clone()
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := b.api.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("POST %s: %s", path, response.Status)
	}
	return nil
}

type jobStatus string

const (
	jobPending   jobStatus = "pending"
	jobRunning   jobStatus = "running"
	jobFailed    jobStatus = "failed"
	jobCanceled  jobStatus = "canceled"
	jobCompleted jobStatus = "completed"
)

func (s jobStatus) activity() activity.State {
	switch s {
	case jobPending, jobRunning:
		return activity.Busy
	case jobFailed, jobCanceled, jobCompleted:
		return activity.Idle
	default:
		return activity.Unknown
	}
}

// Activity reports whether Bazarr runs any job, such as a search or a sync with Sonarr,
// or a scheduled task, such as a backup.
func (b *Bazarr) Activity(ctx context.Context) (activity.State, error) {
	var tasks struct {
		Data []struct {
			Running bool `json:"job_running"`
		}
	}
	if err := b.api.Get(ctx, "/system/tasks", &tasks); err != nil {
		return activity.Unknown, err
	}
	// The jobs are read last because tasks start jobs.
	var jobs struct {
		Data []struct{ Status jobStatus }
	}
	if err := b.api.Get(ctx, "/system/jobs", &jobs); err != nil {
		return activity.Unknown, err
	}
	state := activity.Idle // min picks the most cautious state.
	for _, task := range tasks.Data {
		if task.Running {
			state = activity.Busy
		}
	}
	for _, job := range jobs.Data {
		state = min(state, job.Status.activity())
	}
	return state, nil
}
