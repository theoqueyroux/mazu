package manage

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/theoqueyroux/pira/internal/servarr"
	"github.com/theoqueyroux/pira/internal/stack"
)

// Quality shows what may be downloaded, or changes it to the values in args, such as "1080p" and
// "15GB".
func (m *Manager) Quality(ctx context.Context, args []string) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		_, err := fmt.Fprintf(m.out, "Radarr and Sonarr pick %s; episodes get their share by "+
			"length.\nTo change it: pira quality 720p|1080p|4K <number>GB\n", configuration.Preference)
		return err
	}
	wanted, err := parsePreference(configuration.Preference, args)
	if err != nil {
		return err
	}
	return m.whileHolding(ctx, func() error {
		if err := m.setPreference(ctx, wanted); err != nil {
			return err
		}
		fmt.Fprintf(m.out, "Radarr and Sonarr now pick %s.\n", wanted)
		return m.offerMove(ctx)
	}, librarian("radarr"), librarian("sonarr"))
}

func librarian(service string) string { return stack.ByName(service).Unit() }

func parsePreference(current servarr.Preference, args []string) (servarr.Preference, error) {
	for _, arg := range args {
		if resolution, ok := servarr.ParseResolution(arg); ok {
			current.Resolution = resolution
			continue
		}
		size, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(arg), "gb")))
		if err != nil {
			return current, fmt.Errorf("quality: %q is neither 720p, 1080p or 4K nor a size "+
				"such as 15GB", arg)
		}
		current.MaxGigabytes = size
	}
	return current, current.Check()
}

// setPreference needs Radarr and Sonarr awake. It saves last, so a rerun completes a failure.
func (m *Manager) setPreference(ctx context.Context, wanted servarr.Preference) error {
	if err := wanted.Check(); err != nil {
		return err
	}
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	clients, err := newClients(configuration)
	if err != nil {
		return err
	}
	if err := parallel(
		func() error { return clients.radarr.Prefer(ctx, wanted) },
		func() error { return clients.sonarr.Prefer(ctx, wanted) },
	); err != nil {
		return err
	}
	configuration.Preference = wanted
	return m.store.Save(configuration)
}

// offerMove asks about the titles that follow another profile.
func (m *Manager) offerMove(ctx context.Context) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	films, err := clients.radarr.OtherTitles(ctx)
	if err != nil {
		return err
	}
	series, err := clients.sonarr.OtherTitles(ctx)
	if err != nil || len(films)+len(series) == 0 || !isTerminal() {
		return err
	}
	agreed, err := m.agree(ctx, fmt.Sprintf("%d films and %d series in the library follow "+
		"another quality profile.\nUse this one for them too? It starts no download. [y/N] ",
		len(films), len(series)))
	if err != nil || !agreed {
		return err
	}
	return m.moveLibrary(ctx)
}

// moveLibrary gives every title the profile that pira keeps.
func (m *Manager) moveLibrary(ctx context.Context) error {
	clients, err := m.clients()
	if err != nil {
		return err
	}
	films, err := clients.radarr.OtherTitles(ctx)
	if err != nil {
		return err
	}
	if err := clients.radarr.MoveTitles(ctx, films); err != nil {
		return err
	}
	series, err := clients.sonarr.OtherTitles(ctx)
	if err != nil {
		return err
	}
	return clients.sonarr.MoveTitles(ctx, series)
}

func (m *Manager) agree(ctx context.Context, question string) (bool, error) {
	answer, err := newPrompt(m.out).ask(ctx, question)
	agreed := []string{"y", "yes"}
	return slices.Contains(agreed, strings.ToLower(strings.TrimSpace(answer))), err
}
