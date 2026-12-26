package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

const (
	replaceTimeout = 5 * time.Minute
	// settleReplaceTimeout is for the last steps, which go on if the user leaves.
	settleReplaceTimeout = time.Minute
	maxReleaseName       = 60
)

// Replacement is a request from the terminal for another subtitle. The season and the episode are
// nil if the user did not say them.
type Replacement struct {
	Text, Language  string
	Season, Episode *int
}

// replacer changes subtitle files. No tool of the server leads here.
type replacer struct {
	*server
	media string // The media folder on this machine.

	library  bazarr.Library
	titleID  int
	video    bazarr.Video
	language bazarr.Language
}

// ReplaceSubtitles lets the user pick another subtitle for a video of the library, which is below
// folder. The ones in that language go once the new one is there, and Bazarr does not take them
// again.
func ReplaceSubtitles(
	ctx context.Context, services Services, folder string, order Replacement, out io.Writer,
	choose Chooser,
) error {
	languages := bazarr.Parse(order.Language)
	if len(languages) == 0 {
		return unknownSubtitles("")
	}
	if len(languages) > 1 {
		return problem("--replace takes one language at a time")
	}
	// A closed terminal must fail a write, not kill the process half way.
	signal.Ignore(syscall.SIGPIPE)
	r := replacer{server: newServer(services), media: folder, language: languages[0]}
	defer r.close()
	fmt.Fprintln(out, "asking bazarr, which can take a minute if it sleeps")
	done, err := r.wakeEach(ctx, "radarr", "sonarr", "bazarr")
	if err != nil {
		return err
	}
	defer done()
	wanted, err := r.pickKnown(ctx, order.Text, choose)
	if err != nil {
		return err
	}
	name, err := r.pickVideo(ctx, wanted, order, choose)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "looking for other %s subtitles, which can take a minute\n", r.language.Name)
	origins, err := r.Bazarr.Origins(ctx, r.library, r.video.ID)
	if err != nil {
		return failed("bazarr", "tell where the subtitles are from", err)
	}
	found, err := r.Bazarr.Find(ctx, r.library, r.video.ID, r.language)
	if err != nil {
		return failed("bazarr", "look for subtitles", err)
	}
	found = slices.DeleteFunc(found, func(f bazarr.Found) bool {
		return slices.ContainsFunc(r.video.Files, func(file bazarr.File) bool {
			return origins[file.Path].Is(f)
		})
	})
	if len(found) == 0 {
		return r.noOther(ctx)
	}
	picked, err := chooseFound(ctx, fmt.Sprintf("%s subtitles for %s:", r.language.Name, name), found,
		choose)
	if err != nil {
		return err
	}
	unlock, err := r.lock(ctx, "title", target{kind: wanted.Kind, id: wanted.ID})
	if err != nil {
		return err
	}
	defer unlock()
	fmt.Fprintln(out, "downloading")
	if err := r.replace(ctx, found[picked], origins); err != nil {
		return err
	}
	did := "replaced"
	if len(r.video.Files) == 0 {
		did = "added"
	}
	text := "\n" + style.Fact(did, r.language.Name+" subtitles of "+name)
	if r.video.Inside {
		text += style.Fact("still there", "those inside the video; pick the new ones in the player")
	}
	_, err = io.WriteString(out, text)
	return err
}

// noOther says that nothing was found, and which sites Bazarr leaves out for now. A download that
// just failed is a usual reason, and what the site has comes back after the pause.
func (r *replacer) noOther(ctx context.Context) error {
	text := "no other " + r.language.Name + " subtitles were found, so nothing was changed"
	pauses, err := r.Bazarr.Pauses(ctx)
	if err != nil || len(pauses) == 0 {
		return problem(text) // It is true without the reason too.
	}
	text += "\n\n"
	for _, pause := range pauses {
		text += style.Fact("paused", pause.Site+", after an error; bazarr asks it again "+pause.Until)
	}
	return problem(strings.TrimSuffix(text, "\n"))
}

// pickVideo finds the film or episode that the user means and returns its name.
func (r *replacer) pickVideo(
	ctx context.Context, wanted match, order Replacement, choose Chooser,
) (string, error) {
	from := r.catalogs[wanted.Kind]
	found, err := from.known(ctx, wanted.ID)
	if err != nil {
		return "", failed(from.service(), "find the title", err)
	}
	r.library, r.titleID = from.subtitles(), found.id
	languages, _, err := r.languages(ctx, from, found.id)
	if err != nil {
		return "", err
	}
	if !slices.Contains(languages, r.language) {
		return "", problem(fmt.Sprintf("bazarr does not look for %s subtitles of this title; first "+
			"run: mazu subtitles %q --add %q", r.language.Name, wanted.name(), r.language.Name))
	}
	videos, err := r.Bazarr.Videos(ctx, r.library, found.id, r.language)
	if err != nil {
		return "", failed("bazarr", "tell which subtitles are there", err)
	}
	videos = slices.DeleteFunc(videos, func(v bazarr.Video) bool {
		return len(v.Files) == 0 && !v.Inside ||
			order.Season != nil && v.Season != *order.Season ||
			order.Episode != nil && v.Episode != *order.Episode
	})
	if len(videos) == 0 {
		return "", problem("there are no " + r.language.Name + " subtitles to replace")
	}
	if wanted.Kind == film {
		if order.Season != nil || order.Episode != nil {
			return "", problem("this is a film, without seasons and episodes")
		}
		r.video = videos[0]
		return wanted.name(), nil
	}
	videos, err = narrow(ctx, videos, "season", choose, func(v bazarr.Video) int { return v.Season })
	if err == nil {
		videos, err = narrow(ctx, videos, "episode", choose,
			func(v bazarr.Video) int { return v.Episode })
	}
	if err != nil {
		return "", err
	}
	r.video = videos[0]
	return wanted.name() + ", " + part(r.video.Season, []int{r.video.Episode}), nil
}

// narrow asks for a season or an episode unless there is only one.
func narrow(
	ctx context.Context, videos []bazarr.Video, what string, choose Chooser,
	number func(bazarr.Video) int,
) ([]bazarr.Video, error) {
	var numbers []int
	for _, video := range videos {
		numbers = append(numbers, number(video))
	}
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)
	index := 0
	if len(numbers) > 1 {
		labels := make([]string, len(numbers))
		for i, n := range numbers {
			labels[i] = fmt.Sprintf("%s %d", what, n)
		}
		var err error
		if index, err = choose(ctx, "which "+what+"?", labels); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(videos, func(v bazarr.Video) bool {
		return number(v) != numbers[index]
	}), nil
}

// chooseFound shows a few subtitles and, if the user wants, all.
func chooseFound(
	ctx context.Context, question string, found []bazarr.Found, choose Chooser,
) (int, error) {
	const none = "none, keep what is there"
	lines := foundLines(found)
	options := append(slices.Clone(lines), none)
	if len(lines) > maxLines {
		options = append(slices.Clone(lines[:maxLines]), fmt.Sprintf("show all %d", len(lines)), none)
	}
	picked, err := choose(ctx, question, options)
	if err == nil && len(lines) > maxLines && picked == maxLines {
		options = append(lines, none)
		picked, err = choose(ctx, question, options)
	}
	if err != nil {
		return 0, err
	}
	if options[picked] == none {
		return 0, problem("nothing was changed")
	}
	return picked, nil
}

// foundLines describes the subtitles in aligned columns.
func foundLines(found []bazarr.Found) []string {
	var text strings.Builder
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	for _, f := range found {
		name := []rune(strings.TrimSpace(string(servarr.CleanText(append(f.Releases, "")[0]))))
		if len(name) > maxReleaseName {
			name = append(name[:maxReleaseName], '…')
		}
		impaired := ""
		if f.HI == "True" {
			impaired = "hearing impaired"
		}
		fmt.Fprintf(table, "%s\tfit: %d%%\t%s\t%s\n", cmp.Or(string(name), "unknown release"), f.Score,
			servarr.CleanText(f.Provider), impaired)
	}
	table.Flush()
	lines := strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return lines
}

// kept is a subtitle file with a second name, so that it survives when Bazarr writes the new one
// over it.
type kept struct {
	bazarr.File
	second string
}

// replace downloads the picked subtitle and then removes the ones before it. If that fails, they
// are as before. A kill in between leaves them under their second name, which is a subtitle too.
func (r *replacer) replace(
	ctx context.Context, picked bazarr.Found, origins map[string]bazarr.Origin,
) error {
	root, err := os.OpenRoot(r.media)
	if err != nil {
		return errUntouched
	}
	defer root.Close()
	var before []kept
	defer func() {
		for _, file := range before {
			root.Remove(onDisk(file.second)) // Bazarr may have done it.
		}
	}()
	for _, file := range r.video.Files {
		second, err := addName(root, file.Path)
		if err != nil {
			return errUntouched
		}
		before = append(before, kept{file, second})
	}
	downloading, cancel := context.WithTimeout(ctx, replaceTimeout)
	defer cancel()
	if err := r.Bazarr.Download(downloading, r.library, r.titleID, r.video.ID, picked); err != nil {
		for _, file := range before {
			if err := root.Rename(onDisk(file.second), onDisk(file.Path)); err != nil {
				before = nil // This name may be the only one left.
				return problem("the download failed, and the subtitle from before is now called " +
					filepath.Base(file.second))
			}
		}
		if ctx.Err() != nil {
			return errInterrupted
		}
		if errors.Is(err, bazarr.ErrNotDownloaded) {
			return problem("bazarr could not download this one, so the subtitles are as before; " +
				"run the command again to pick another")
		}
		return failed("bazarr", "download the subtitle", err)
	}
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), settleReplaceTimeout)
	defer stop()
	now, err := r.Bazarr.Origins(ctx, r.library, r.video.ID)
	if err != nil {
		return failed("bazarr", "tell what it downloaded", err)
	}
	for _, file := range before {
		if err := r.retire(ctx, root, file, origins[file.Path], now); err != nil {
			return problem("the new subtitle is there, but bazarr could not remove or block the old " +
				"one; `mazu subtitles` shows what is there")
		}
	}
	return nil
}

const errUntouched = problem("the subtitle file from before cannot be kept until the new one is " +
	"there, so nothing was changed")

// retire removes a file from before and keeps Bazarr from downloading the same again.
func (r *replacer) retire(
	ctx context.Context, root *os.Root, file kept, origin bazarr.Origin,
	now map[string]bazarr.Origin,
) error {
	overwritten := !sameFile(root, file.Path, file.second)
	// Sites do not always tell which one is there already, so the user can have picked it again.
	again := false
	for path, other := range now {
		again = again || other == origin && (path != file.Path || overwritten)
	}
	if origin.ID != "" && !again {
		// Blocking deletes a file, and the first name may be that of the new one.
		path := file.Path
		if overwritten {
			path = file.second
		}
		return r.Bazarr.Block(ctx, r.library, r.titleID, r.video.ID, r.language, path, origin)
	}
	if overwritten {
		return nil
	}
	return r.Bazarr.Delete(ctx, r.library, r.titleID, r.video.ID, r.language, file.File)
}

// addName gives a subtitle a second name that Bazarr takes for one of the same video and language,
// which it has to be for Block. For that, the name may have one of these words and no other.
func addName(root *os.Root, path string) (string, error) {
	extension := filepath.Ext(path)
	base := strings.TrimSuffix(path, extension)
	switch word := filepath.Ext(base); strings.ToLower(word) {
	case ".hi", ".cc", ".sdh", ".custom", ".normal", ".default":
		base = strings.TrimSuffix(base, word)
	}
	err := os.ErrExist
	for _, word := range []string{".custom", ".normal", ".default"} {
		second := base + word + extension
		if err = root.Link(onDisk(path), onDisk(second)); err == nil {
			return second, nil
		}
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	return "", err
}

// onDisk returns the path below the media folder of a file in a container.
func onDisk(path string) string { return strings.TrimPrefix(path, containerMedia) }

func sameFile(root *os.Root, a, b string) bool {
	first, err := root.Lstat(onDisk(a))
	if err != nil {
		return false
	}
	second, err := root.Lstat(onDisk(b))
	return err == nil && os.SameFile(first, second)
}
