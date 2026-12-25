package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

const (
	deleteTimeout = 5 * time.Minute
	// goneTimeout is for files that Radarr, Sonarr and qBittorrent delete after they answered.
	goneTimeout  = 30 * time.Second
	goneInterval = 200 * time.Millisecond
	// containerMedia is where the services have the media folder.
	containerMedia = "/media/"
)

const errNoDisk = problem("nothing was deleted, as the media disk is not mounted; mount it " +
	"first, with the command that `mazu status` shows")

// Asker returns the line that the user types as an answer.
type Asker func(ctx context.Context, question string) (string, error)

// remover deletes the title that the user names in the terminal. No tool of the server leads here.
type remover struct {
	*server
	media string // The media folder on this machine.
}

// removal is all that goes with a title. Its folder goes as a whole, with subtitles and the like.
type removal struct {
	title     title
	folder    string
	contents  media.Title
	downloads []doomed
	// loose counts the videos of complete downloads that the library does not have.
	loose int
	// stays names the downloads of the title that are kept, with the reason.
	stays []string
}

// doomed is a download and where its files can be on this machine.
type doomed struct {
	hash     string
	complete bool
	files    []string
}

// Delete deletes a film or series of the library, with its videos and downloads, once the user
// confirms it. The videos are below folder.
func Delete(
	ctx context.Context, services Services, folder, text string, out io.Writer, choose Chooser,
	ask Asker,
) error {
	if services.CheckMedia() != nil {
		return errNoDisk
	}
	// A closed terminal must fail a write, not kill the process half way.
	signal.Ignore(syscall.SIGPIPE)
	r := remover{newServer(services), folder}
	defer r.close()
	fmt.Fprintln(out, "looking in the library, which takes some seconds if the services sleep")
	done, err := r.wakeEach(ctx, "radarr", "sonarr")
	if err != nil {
		return err
	}
	defer done()
	wanted, err := r.pick(ctx, text, choose)
	if err != nil {
		return err
	}
	shown, err := r.look(ctx, wanted)
	if err != nil {
		return err
	}
	summary, err := shown.text(wanted)
	if err != nil {
		return err
	}
	answer, err := ask(ctx, summary+"\nThis cannot be undone. To go on, type \"yes\": ")
	if err != nil || strings.TrimSpace(answer) != "yes" {
		return problem("nothing was deleted")
	}
	freed, err := r.remove(ctx, wanted, shown)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, "\n"+style.Fact("deleted", wanted.name())+
		style.Fact("free again", formatSize(freed)))
	return err
}

// pick finds the title that the user means. Enter takes none of several.
func (r remover) pick(ctx context.Context, text string, choose Chooser) (match, error) {
	found, err := r.findKnown(ctx, text)
	if err != nil || len(found) == 1 {
		return append(found, match{})[0], err
	}
	index, err := choose(ctx, "delete which one?", append([]string{"none"}, labels(found)...))
	if err != nil || index == 0 {
		return match{}, problem("nothing was deleted")
	}
	return found[index-1], nil
}

func (m match) name() string { return titled(string(m.Title), m.Year) }

// look finds what belongs to a title and to no other one, and changes nothing. Radarr, Sonarr and
// qBittorrent must be awake.
func (r remover) look(ctx context.Context, wanted match) (removal, error) {
	if r.CheckMedia() != nil {
		return removal{}, errNoDisk
	}
	from := r.catalogs[wanted.Kind]
	service := from.service()
	found, err := from.known(ctx, wanted.ID)
	if err != nil {
		return removal{}, failed(service, "find the title", err)
	}
	folder, err := from.Folder(ctx, found.id)
	if errors.Is(err, servarr.ErrFolder) {
		return removal{}, problem("nothing was deleted: the folder of this title is outside the " +
			"library, or another title is in it too; delete it in " + service)
	}
	if err != nil {
		return removal{}, failed(service, "tell the folder of the title", err)
	}
	what := removal{title: found, folder: r.onHost(folder)}
	if what.contents, err = media.ReadTitle(what.folder); err != nil {
		return removal{}, err
	}
	owners, err := r.owners(ctx, from, found.id)
	if err != nil {
		return removal{}, err
	}
	links, err := media.ReadLinks(r.media)
	if err != nil {
		return removal{}, err
	}
	client, err := r.QBittorrent()
	if err != nil {
		return removal{}, err
	}
	torrents, err := r.torrents(ctx)
	if err != nil {
		return removal{}, failed("qbittorrent", "list its downloads", err)
	}
	for _, torrent := range torrents {
		names, err := client.Files(ctx, torrent.Hash)
		if err != nil {
			return removal{}, failed("qbittorrent", "list the files of a download", err)
		}
		var known []int
		if torrent.Category == service {
			known = owners[strings.ToUpper(torrent.Hash)]
		}
		if err := r.judge(&what, wanted.Kind, torrent, names, known, links); err != nil {
			return removal{}, err
		}
	}
	return what, nil
}

// owners returns the titles that Radarr or Sonarr know each download to be for, by its hash in
// capitals.
func (r remover) owners(
	ctx context.Context, from catalog, titleID int,
) (map[string][]int, error) {
	// The queue is read first: a download that leaves it meanwhile shows up in the history.
	queue, err := from.FreshQueue(ctx)
	if err != nil {
		return nil, failed(from.service(), "list its downloads", err)
	}
	owners, err := from.Downloads(ctx)
	if err != nil {
		return nil, failed(from.service(), "tell its history", err)
	}
	for _, item := range queue {
		id := item.MovieID + item.SeriesID
		if id == titleID && item.Import == servarr.ImportRunning {
			return nil, problem("nothing was deleted: a download of this title is being added to the " +
				"library right now; try again in a minute")
		}
		if id > 0 {
			hash := strings.ToUpper(item.DownloadID)
			owners[hash] = append(owners[hash], id)
		}
	}
	return owners, nil
}

// judge adds a torrent to what if it belongs to the title: known says so, or it shares a file with
// the folder of the title. If it may have videos of others, it stays.
func (r remover) judge(
	what *removal, kind kind, torrent qbittorrent.Torrent, names []string, known []int,
	links media.Links,
) error {
	var own, others bool
	for _, id := range known {
		own, others = own || id == what.title.id, others || id != what.title.id
	}
	download := doomed{hash: torrent.Hash, complete: torrent.Progress >= 1}
	videos, loose := 0, 0
	for _, name := range names {
		inLibrary := false
		for _, folder := range []string{torrent.SavePath, torrent.DownloadPath} {
			if folder == "" {
				continue
			}
			file := filepath.Join(r.onHost(folder), name)
			download.files = append(download.files, file)
			titles, err := links.Folders(file)
			if err != nil {
				return err
			}
			for _, title := range titles {
				own, others = own || title == what.folder, others || title != what.folder
				inLibrary = true
			}
		}
		if media.IsMainVideo(name) {
			videos++
			if !inLibrary {
				loose++
			}
		}
	}
	if !own {
		return nil
	}
	name := string(servarr.CleanText(torrent.Name))
	if !requested(torrent) || !torrent.InDownloads() {
		what.stays = append(what.stays, name+", which mazu did not download")
		return nil
	}
	// A second video in the download of a film can be another film, and only its name could tell.
	if others || kind == film && videos > 1 {
		what.stays = append(what.stays, name+", which has other videos too")
		return nil
	}
	if torrent.State.IsUnsettled() {
		return problem("nothing was deleted: qBittorrent is checking or moving a download of this " +
			"title; try again in a minute")
	}
	if download.complete {
		what.loose += loose
	}
	what.downloads = append(what.downloads, download)
	return nil
}

func (r remover) onHost(path string) string {
	return filepath.Join(r.media, strings.TrimPrefix(path, containerMedia))
}

func (w removal) freed() (int64, error) {
	var files []string
	for _, download := range w.downloads {
		files = append(files, download.files...)
	}
	return media.Freed(w.folder, files)
}

// text shows people what would be deleted.
func (w removal) text(wanted match) (string, error) {
	freed, err := w.freed()
	if err != nil {
		return "", err
	}
	text := "\n"
	add := func(label, value string) { text += style.Fact(label, value) }
	add(string(wanted.Kind), wanted.name())
	if wanted.Kind == series {
		add("seasons", joinSeasons(w.contents.Seasons))
	}
	add("videos", fmt.Sprint(w.contents.Videos))
	downloads := fmt.Sprint(len(w.downloads))
	unfinished := slices.DeleteFunc(slices.Clone(w.downloads), func(d doomed) bool {
		return d.complete
	})
	if len(unfinished) > 0 {
		downloads += fmt.Sprintf(", unfinished: %d", len(unfinished))
	}
	if w.loose > 0 {
		downloads += fmt.Sprintf(", with videos that are not in the library: %d", w.loose)
	}
	add("downloads", downloads)
	space := formatSize(freed)
	if freed < w.contents.Bytes {
		space += ", as a download keeps the rest"
	}
	add("space", space)
	for _, stays := range w.stays {
		add("stays", stays)
	}
	return text, nil
}

// remove deletes what the user saw, or nothing if that changed. The title goes last, so that a
// second run finds what an interrupted one left.
func (r remover) remove(ctx context.Context, wanted match, shown removal) (int64, error) {
	from := r.catalogs[wanted.Kind]
	// A request in another conversation may be about to download more of the title.
	for _, purpose := range []string{"title", "queue"} {
		unlock, err := r.lock(ctx, purpose, target{kind: wanted.Kind, id: wanted.ID})
		if err != nil {
			return 0, err
		}
		defer unlock()
	}
	current, err := r.look(ctx, wanted)
	if err != nil {
		return 0, err
	}
	if !reflect.DeepEqual(current, shown) {
		return 0, problem("nothing was deleted: the title or its downloads changed meanwhile; run " +
			"the command again to see what is there now")
	}
	freed, err := current.freed()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteTimeout)
	defer cancel()
	service, id := from.service(), current.title.id
	stopped := func(service, action string, err error) error {
		return problem(fmt.Sprintf("%v\n\n%s%smazu delete %q", failed(service, action, err),
			style.Fact("left", current.left()), style.Label("to finish"), wanted.name()))
	}
	if err := from.Ignore(ctx, id); err != nil {
		return 0, stopped(service, "stop looking for the title", err)
	}
	if err := r.removeDownloads(ctx, current.downloads); err != nil {
		return 0, stopped("qbittorrent", "delete the downloads", err)
	}
	if err := from.DeleteVideos(ctx, id); err != nil {
		return 0, stopped(service, "delete the videos", err)
	}
	if err := from.Delete(ctx, id); err != nil {
		return 0, stopped(service, "take the title out of the library", err)
	}
	if err := waitGone(ctx, current.folder); err != nil {
		return 0, problem(fmt.Sprintf("the title is out of the library, but %s did not delete all "+
			"of its folder\n\n%s%sdelete that folder yourself", service,
			style.Fact("left", current.folder), style.Label("to finish")))
	}
	return freed, nil
}

func (r remover) removeDownloads(ctx context.Context, downloads []doomed) error {
	client, err := r.QBittorrent()
	if err != nil {
		return err
	}
	for _, download := range downloads {
		if err := client.Delete(ctx, download.hash); err != nil {
			return err
		}
		if err := waitGone(ctx, download.files...); err != nil {
			return err
		}
	}
	return nil
}

// waitGone returns once nothing is at paths any more.
func waitGone(ctx context.Context, paths ...string) error {
	ctx, cancel := context.WithTimeout(ctx, goneTimeout)
	defer cancel()
	for {
		if there, err := media.Exists(paths...); err != nil || !there {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(goneInterval):
		}
	}
}

// left tells what an interrupted removal did not delete.
func (w removal) left() string {
	contents, err := media.ReadTitle(w.folder)
	if err != nil {
		return "the title; the media folder cannot be read"
	}
	text := fmt.Sprintf("the title, videos: %d", contents.Videos)
	for _, download := range w.downloads {
		for _, file := range download.files {
			if there, err := media.Exists(file); err != nil || there {
				text += "\n            " + file
			}
		}
	}
	return text
}
