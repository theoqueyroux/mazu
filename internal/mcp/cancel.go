package mcp

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/style"
)

// Cancel stops the unfinished download that text names, in the same way as the tool cancel.
func Cancel(
	ctx context.Context, services Services, text string, out io.Writer, choose Chooser,
) error {
	s := newServer(services)
	defer s.close()
	done, err := s.wake(ctx, "qbittorrent")
	if err != nil {
		return err
	}
	defer done()
	torrents, err := s.torrents(ctx)
	if err != nil {
		return failed("qbittorrent", "list its downloads", err)
	}
	torrent, err := pickUnfinished(ctx, torrents, text, choose)
	if err != nil {
		return err
	}
	if _, err := s.cancel(ctx, cancelInput{ID: torrent.Hash}); err != nil {
		return err
	}
	_, err = io.WriteString(out, style.Fact("canceled", readable(torrent.Name))+
		style.Fact("deleted", "what was there of it"))
	return err
}

// pickUnfinished finds the download that the user means, by the name that List shows.
func pickUnfinished(
	ctx context.Context, torrents []qbittorrent.Torrent, text string, choose Chooser,
) (qbittorrent.Torrent, error) {
	var exact, similar []qbittorrent.Torrent
	for _, torrent := range torrents {
		name := readable(torrent.Name)
		switch {
		case !requested(torrent):
		case strings.EqualFold(name, text):
			exact = append(exact, torrent)
		case strings.Contains(strings.ToLower(name), strings.ToLower(text)):
			similar = append(similar, torrent)
		}
	}
	// Before the complete ones go: the exact name of one must not cancel another.
	if len(exact) > 0 {
		similar = exact
	}
	if len(similar) == 0 {
		return qbittorrent.Torrent{}, problem(fmt.Sprintf("no download is called %q; `mazu ls` "+
			"shows them", text))
	}
	similar = slices.DeleteFunc(similar, func(t qbittorrent.Torrent) bool { return t.Progress >= 1 })
	switch len(similar) {
	case 0:
		return qbittorrent.Torrent{}, errComplete
	case 1:
		return similar[0], nil
	}
	slices.SortFunc(similar, func(a, b qbittorrent.Torrent) int {
		return strings.Compare(a.Name, b.Name)
	})
	options := []string{"none"} // The first is what Enter takes.
	for _, torrent := range similar {
		options = append(options, readable(torrent.Name)+", "+amount(torrent, isPaused))
	}
	index, err := choose(ctx, "cancel which one?", options)
	if err != nil {
		return qbittorrent.Torrent{}, problem("nothing was canceled, as several downloads match; " +
			"type more of the name")
	}
	if index == 0 {
		return qbittorrent.Torrent{}, problem("nothing was canceled")
	}
	return similar[index-1], nil
}

const errComplete = problem("this download is complete; cancel only stops unfinished ones")

// requested tells the downloads of Radarr and Sonarr from those that the user added.
func requested(torrent qbittorrent.Torrent) bool {
	return torrent.Category == "radarr" || torrent.Category == "sonarr"
}

type cancelInput struct {
	ID string `json:"download_id" jsonschema:"from status"`
}

type cancelOutput struct {
	Canceled bool              `json:"canceled"`
	Name     servarr.Untrusted `json:"untrusted_name"`
}

func (s *server) cancel(ctx context.Context, in cancelInput) (cancelOutput, error) {
	done, err := s.wake(ctx, "qbittorrent")
	if err != nil {
		return cancelOutput{}, err
	}
	defer done()
	client, err := s.QBittorrent()
	if err != nil {
		return cancelOutput{}, err
	}
	torrent, err := findUnfinished(ctx, client, in.ID)
	if err != nil {
		return cancelOutput{}, err
	}
	if err := client.Cancel(ctx, torrent.Hash); err != nil {
		return cancelOutput{}, failed("qbittorrent",
			"cancel the download, which may be checking or moving its files", err)
	}
	s.listings.Clear() // They reject the release for being downloaded.
	return cancelOutput{Canceled: true, Name: servarr.CleanText(torrent.Name)}, nil
}

// findUnfinished only knows the downloads of Radarr and Sonarr, not those the user added.
func findUnfinished(
	ctx context.Context, client *qbittorrent.Client, id string,
) (qbittorrent.Torrent, error) {
	torrents, err := client.Torrents(ctx)
	if err != nil {
		return qbittorrent.Torrent{}, failed("qbittorrent", "list its downloads", err)
	}
	for _, torrent := range torrents {
		if !requested(torrent) || !strings.EqualFold(torrent.Hash, id) {
			continue
		}
		if torrent.Progress >= 1 {
			return torrent, errComplete
		}
		return torrent, nil
	}
	return qbittorrent.Torrent{}, problem("no download has this download_id; status lists them")
}
