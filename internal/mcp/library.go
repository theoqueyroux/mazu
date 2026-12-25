package mcp

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

// List shows what the library has and what is on its way there. With text, it shows only the names
// that contain it. The files, which read looks at, tell what is there; services only wake for a
// download that waits.
func List(
	ctx context.Context, services Services, read func() (media.Contents, error), text string,
	out io.Writer,
) error {
	seen, _, err := look(ctx, services, read, text, true, nil)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, seen)
	return err
}

// look returns what List shows, and the downloads in it. It leaves sleeping services alone unless
// wakes is set. What needs the user is taken from earlier once the service that knows why sleeps.
func look(
	ctx context.Context, services Services, read func() (media.Contents, error), text string,
	wakes bool, earlier []download,
) (string, []download, error) {
	contents, err := read()
	if err != nil {
		return "", nil, err
	}
	downloads, problems, err := underWay(ctx, services, contents, wakes, earlier)
	if err != nil {
		return "", nil, err
	}
	// What was imported meanwhile is no download any more, and has to show up in the library.
	if contents, err = read(); err != nil {
		return "", nil, err
	}
	has := func(name string) bool {
		return strings.Contains(strings.ToLower(name), strings.ToLower(text))
	}
	films, series := named(contents.Films, has), named(contents.Series, has)
	downloads = slices.DeleteFunc(downloads, func(d download) bool {
		return !has(readable(d.torrent.Name))
	})
	var parts []string
	if len(films) > 0 {
		parts = append(parts, filmTable(films))
	}
	if len(series) > 0 {
		parts = append(parts, seriesTable(series))
	}
	if text == "" && len(parts) == 0 {
		parts = append(parts, "the library is empty\n")
	}
	// The downloads come last, where they stay in view below a large library.
	if len(downloads) > 0 {
		parts = append(parts, downloadTable(downloads))
	} else if text == "" && len(problems) == 0 {
		parts = append(parts, "nothing is downloading\n")
	}
	for _, d := range downloads {
		if d.State == isBlocked {
			parts = append(parts, style.Fact("needs you", readable(d.torrent.Name))+
				style.Fact("why", d.why)+style.Fact("what to do", d.remedy))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("nothing in the library or on its way is called %q\n", text))
	}
	if len(problems) > 0 {
		parts = append(parts, "not every download can be shown\n"+strings.Join(problems, "\n")+"\n")
	}
	return strings.Join(parts, "\n"), downloads, nil
}

func named(titles []media.Title, has func(name string) bool) []media.Title {
	return slices.DeleteFunc(slices.Clone(titles), func(t media.Title) bool { return !has(t.Name) })
}

// underWay returns the downloads that are not in the library. Without wakes, it cannot see those
// that only a sleeping service knows.
func underWay(
	ctx context.Context, services Services, contents media.Contents, wakes bool,
	earlier []download,
) (downloads []download, problems []string, err error) {
	s := newServer(services)
	defer s.close()
	states, err := s.States(ctx)
	if err != nil {
		return nil, nil, err
	}
	sleeps := func(service string) bool { return byName(states, service).State != stateRunning }
	var needed []string
	for _, service := range []string{"radarr", "sonarr"} {
		if contents.Waiting[service] && sleeps(service) {
			needed = append(needed, service)
		}
	}
	// Radarr and Sonarr wake it too.
	if len(needed) == 0 && contents.Unfinished && sleeps("qbittorrent") {
		needed = []string{"qbittorrent"}
	}
	if !wakes {
		needed = nil
	}
	if len(needed) > 0 {
		done, err := s.wakeEach(ctx, needed...)
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			defer done()
		}
		if states, err = s.States(ctx); err != nil {
			return nil, nil, err
		}
	}
	if sleeps("qbittorrent") {
		return nil, problems, nil
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	all, failures := s.downloads(ctx, states, len(needed) > 0, false)
	for _, d := range all {
		if d.State == isImported {
			continue
		}
		if d.State == isDownloaded && sleeps(d.torrent.Category) {
			i := slices.IndexFunc(earlier, func(e download) bool {
				return e.ID == d.ID && e.State == isBlocked
			})
			if i >= 0 {
				d = earlier[i]
			}
		}
		switch d.State {
		case isPaused, isBlocked, isFailed:
		case isDownloaded:
			// A service that sleeps imports nothing, and one that just looked would have begun.
			d.moves = !sleeps(d.torrent.Category) && len(needed) == 0
		default:
			d.moves = true
		}
		downloads = append(downloads, d)
	}
	return downloads, append(problems, failures...), nil
}

func filmTable(films []media.Title) string {
	return table("film\tsize", films, func(t media.Title) []string {
		return []string{string(servarr.CleanText(t.Name)), formatSize(t.Bytes)}
	})
}

func seriesTable(series []media.Title) string {
	return table("series\tseasons\tvideos\tsize", series, func(t media.Title) []string {
		return []string{
			string(servarr.CleanText(t.Name)), joinSeasons(t.Seasons),
			strconv.Itoa(t.Videos), formatSize(t.Bytes),
		}
	})
}

func downloadTable(downloads []download) string {
	return table("download\tdone\tsize\tleft\tstate", downloads, func(d download) []string {
		t, size, left, state := d.torrent, "-", "-", inWords[d.State]
		if t.Size > 0 {
			size = formatSize(t.Size)
		}
		switch {
		case d.State == isDownloading && t.Speed > 0 && t.SecondsLeft < qbittorrent.Forever:
			left = strings.TrimPrefix(formatTime(time.Duration(t.SecondsLeft)*time.Second), "about ")
		case d.State == isStalled && t.Seeders >= 0:
			state = fmt.Sprintf("stalled, seeders: %d", t.Seeders)
		case d.State == isStalled:
			state = "stalled"
		}
		return []string{
			readable(t.Name), fmt.Sprintf("%d%%", int(t.Progress*100)), size, left, state,
		}
	})
}

// table aligns one line for each row below the heading.
func table[T any](heading string, rows []T, cells func(T) []string) string {
	lines := make([][]string, len(rows))
	for i, row := range rows {
		lines[i] = cells(row)
	}
	return style.Table(strings.Split(heading, "\t"), lines)
}

// joinSeasons writes sorted numbers such as "1-3, 5, specials".
func joinSeasons(numbers []int) string {
	var parts []string
	for i := 0; i < len(numbers); i++ {
		first := i
		for i+1 < len(numbers) && numbers[first] > 0 && numbers[i+1] == numbers[i]+1 {
			i++
		}
		switch {
		case numbers[first] == 0:
			continue
		case first == i:
			parts = append(parts, strconv.Itoa(numbers[i]))
		default:
			parts = append(parts, fmt.Sprintf("%d-%d", numbers[first], numbers[i]))
		}
	}
	if slices.Contains(numbers, 0) {
		parts = append(parts, "specials")
	}
	return cmp.Or(strings.Join(parts, ", "), "-")
}
