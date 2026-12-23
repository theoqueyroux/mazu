package mcp

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/theoqueyroux/pira/internal/qbittorrent"
	"github.com/theoqueyroux/pira/internal/servarr"
)

// statusTimeout keeps status fast when a service hangs.
const statusTimeout = 10 * time.Second

type statusInput struct {
	Wake bool `json:"wake,omitempty" jsonschema:"start sleeping services to list every download"`
}

type statusOutput struct {
	Downloads []download `json:"downloads"`
	Note      string     `json:"note,omitempty"`
	Problems  []string   `json:"problems,omitempty"`
	Services  []Service  `json:"services"`
}

type download struct {
	ID        string            `json:"download_id" jsonschema:"pass it to cancel"`
	Kind      kind              `json:"kind"`
	State     progress          `json:"state" jsonschema:"in_library is the end"`
	Percent   int               `json:"percent"`
	SizeBytes int64             `json:"size_bytes"`
	Size      string            `json:"size"`
	Seeders   int               `json:"seeders" jsonschema:"-1 when unknown"`
	Name      servarr.Untrusted `json:"untrusted_name"`
	Reasons   []string          `json:"untrusted_reasons,omitempty"`
}

// progress is how far a download is on its way into the library.
type progress string

const (
	isQueued      progress = "queued"
	isPreparing   progress = "preparing"
	isDownloading progress = "downloading"
	isStalled     progress = "stalled"
	isPaused      progress = "paused"
	isChecking    progress = "checking_files"
	isDownloaded  progress = "downloaded"
	isImporting   progress = "importing"
	isBlocked     progress = "import_needs_the_user"
	isImported    progress = "in_library"
	isFailed      progress = "failed"
	isUnknown     progress = "unknown"
)

// imports is what Radarr or Sonarr know about their downloads, by hash in capitals.
type imports struct {
	queue map[string]servarr.QueueItem
	done  map[string]bool
}

func (s *server) status(ctx context.Context, in statusInput) (statusOutput, error) {
	if in.Wake {
		done, err := s.wakeAll(ctx)
		if err != nil {
			return statusOutput{}, err
		}
		defer done()
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	services, err := s.States(ctx)
	if err != nil {
		return statusOutput{}, err
	}
	out := statusOutput{Downloads: []download{}, Services: services}
	if s.CheckMedia() != nil {
		out.Problems = append(out.Problems, "the media disk is not mounted; mount it on the "+
			"server, where `pira status` shows the command")
	}
	if !running(services, "qbittorrent") {
		out.Note = "qBittorrent is not running, so nothing is being downloaded. Set wake to " +
			"list paused and past downloads too."
		return out, nil
	}
	var problems []string
	out.Downloads, problems = s.downloads(ctx, services, in.Wake)
	out.Problems = append(out.Problems, problems...)
	if slices.ContainsFunc(out.Downloads, func(d download) bool {
		return d.State == isDownloaded
	}) {
		out.Note = "A downloaded video reaches the library within about a minute. If its state " +
			"stays the same, Radarr or Sonarr sleeps; set wake to ask them."
	}
	return out, nil
}

func (s *server) wakeAll(ctx context.Context) (done func(), err error) {
	var releases [2]func()
	var failures [2]error
	var group sync.WaitGroup
	for i, service := range []string{"radarr", "sonarr"} {
		group.Go(func() { releases[i], failures[i] = s.wake(ctx, service) })
	}
	group.Wait()
	done = func() {
		for _, release := range releases {
			if release != nil {
				release()
			}
		}
	}
	for _, failure := range failures {
		if failure != nil {
			done()
			return nil, failure
		}
	}
	return done, nil
}

func running(services []Service, name string) bool {
	return slices.ContainsFunc(services, func(s Service) bool {
		return s.Name == name && s.State == stateRunning
	})
}

func (s *server) downloads(
	ctx context.Context, services []Service, fresh bool,
) ([]download, []string) {
	kinds := []kind{film, series}
	known := make([]imports, len(kinds))
	failures := make([]error, len(kinds)+1)
	var torrents []qbittorrent.Torrent
	var group sync.WaitGroup
	group.Go(func() { torrents, failures[len(kinds)] = s.torrents(ctx) })
	for i, k := range kinds {
		if from := s.catalogs[k]; running(services, from.service()) {
			group.Go(func() { known[i], failures[i] = readImports(ctx, from, fresh) })
		}
	}
	group.Wait()
	downloads := []download{}
	for i, k := range kinds {
		for _, torrent := range torrents {
			if torrent.Category == s.catalogs[k].service() {
				downloads = append(downloads, known[i].describe(k, torrent))
			}
		}
	}
	var problems []string
	for i, service := range []string{"radarr", "sonarr", "qbittorrent"} {
		if failures[i] != nil {
			problem := failed(service, "report its downloads", failures[i])
			problems = append(problems, problem.Error())
		}
	}
	return downloads, problems
}

func (s *server) torrents(ctx context.Context) ([]qbittorrent.Torrent, error) {
	client, err := s.QBittorrent()
	if err != nil {
		return nil, err
	}
	return client.Torrents(ctx)
}

func readImports(ctx context.Context, from catalog, fresh bool) (imports, error) {
	read := from.Queue
	if fresh {
		read = from.FreshQueue
	}
	// The queue is read first: a download that leaves it meanwhile shows up as imported.
	queue, err := read(ctx)
	if err != nil {
		return imports{}, err
	}
	known := imports{queue: make(map[string]servarr.QueueItem, len(queue))}
	for _, item := range queue {
		known.queue[item.DownloadID] = item
	}
	known.done, err = from.Imported(ctx)
	return known, err
}

func (i imports) describe(k kind, torrent qbittorrent.Torrent) download {
	hash := strings.ToUpper(torrent.Hash)
	item, queued := i.queue[hash]
	d := download{
		ID: torrent.Hash, Kind: k, State: torrentProgress(torrent),
		Percent: int(torrent.Progress * 100), SizeBytes: torrent.Size,
		Size: formatSize(torrent.Size), Seeders: torrent.Seeders, Name: clean(torrent.Name),
	}
	if d.State == isDownloaded && queued {
		d.State = importProgress(item)
	}
	if d.State == isDownloaded && i.done[hash] {
		d.State = isImported
	}
	if d.State == isBlocked {
		d.Reasons = reasons(item)
	}
	return d
}

func torrentProgress(torrent qbittorrent.Torrent) progress {
	switch torrent.State {
	case qbittorrent.MissingFiles, qbittorrent.Failed:
		return isFailed
	case qbittorrent.CheckingIncomplete, qbittorrent.CheckingComplete,
		qbittorrent.CheckingResumeData, qbittorrent.Moving:
		return isChecking
	case qbittorrent.Downloading, qbittorrent.ForcedDownloading:
		return isDownloading
	case qbittorrent.StalledDownloading:
		return isStalled
	case qbittorrent.QueuedDownloading:
		return isQueued
	case qbittorrent.StoppedDownloading:
		return isPaused
	case qbittorrent.FetchingMetadata, qbittorrent.ForcedMetadata:
		return isPreparing
	case qbittorrent.Uploading, qbittorrent.ForcedUploading, qbittorrent.StalledUploading,
		qbittorrent.QueuedUploading, qbittorrent.StoppedUploading:
		return isDownloaded
	default:
		return isUnknown
	}
}

func importProgress(item servarr.QueueItem) progress {
	switch item.Import {
	case servarr.ImportBlocked, servarr.ImportFailed, servarr.ImportFailedPending,
		servarr.ImportIgnored:
		return isBlocked
	case servarr.ImportDone:
		return isImported
	case servarr.ImportDownloading: // The app looks for news once a minute.
		return isDownloaded
	}
	if item.Health != servarr.HealthOK {
		return isBlocked
	}
	return isImporting
}

// reasons leaves out messages with a path, which is none of the client's business.
func reasons(item servarr.QueueItem) []string {
	found := []string{}
	for _, group := range item.Problems {
		for _, message := range group.Messages {
			if !strings.ContainsAny(string(message), `/\`) {
				found = append(found, string(message))
			}
		}
	}
	return found
}
