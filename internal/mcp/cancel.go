package mcp

import (
	"context"
	"strings"

	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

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
		owned := torrent.Category == "radarr" || torrent.Category == "sonarr"
		if !owned || !strings.EqualFold(torrent.Hash, id) {
			continue
		}
		if torrent.Progress >= 1 {
			return torrent, problem("this download is complete; cancel only stops unfinished ones")
		}
		return torrent, nil
	}
	return qbittorrent.Torrent{}, problem("no download has this download_id; status lists them")
}
