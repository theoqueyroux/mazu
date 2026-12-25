package mcp

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/theoqueyroux/mazu/internal/qbittorrent"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	barWidth = 12
	maxName  = 80
)

var inWords = map[progress]string{
	isQueued:      "waiting for its turn",
	isPreparing:   "getting ready",
	isDownloading: "downloading",
	isStalled:     "stalled, as nobody is sending data right now",
	isPaused:      "paused",
	isChecking:    "checking the files",
	isDownloaded:  "downloaded, not in the library yet",
	isImporting:   "downloaded, being added to the library",
	isBlocked:     "downloaded, but it needs you",
	isImported:    "in the library, ready to watch",
	isFailed:      "failed",
	isUnknown:     "in a state that mazu does not know",
}

// display writes a download for people, in lines that read well with and without Markdown.
func display(torrent qbittorrent.Torrent, state progress) servarr.Untrusted {
	lines := []string{"**" + readable(torrent.Name) + "**"}
	if state == isImported {
		lines = append(lines, "- "+inWords[state]+", "+formatSize(torrent.Size))
		return servarr.Untrusted(strings.Join(lines, "\n"))
	}
	percent := int(torrent.Progress * 100)
	filled := percent * barWidth / 100
	lines = append(lines, fmt.Sprintf("- %s%s %d%%, %s", strings.Repeat("▓", filled),
		strings.Repeat("░", barWidth-filled), percent, inWords[state]))
	if torrent.Size > 0 {
		lines = append(lines, "- "+amount(torrent, state))
	}
	return servarr.Untrusted(strings.Join(lines, "\n"))
}

// amount tells speed and time only while data arrives: at other times they mean nothing. Seeders
// tell whether a stalled download can go on.
func amount(torrent qbittorrent.Torrent, state progress) string {
	if torrent.Progress >= 1 {
		return formatSize(torrent.Size)
	}
	done := int64(torrent.Progress * float64(torrent.Size))
	text := formatSize(done) + " of " + formatSize(torrent.Size)
	if state == isStalled && torrent.Seeders >= 0 {
		return text + fmt.Sprintf(", seeders: %d", torrent.Seeders)
	}
	if state != isDownloading || torrent.Speed <= 0 {
		return text
	}
	text += " at " + formatSize(torrent.Speed) + "/s"
	if torrent.SecondsLeft < qbittorrent.Forever {
		text += ", " + formatTime(time.Duration(torrent.SecondsLeft)*time.Second) + " left"
	}
	return text
}

// formatTime rounds, as the speed of a download changes all the time.
func formatTime(left time.Duration) string {
	minutes := int(left.Round(time.Minute).Minutes())
	switch {
	case minutes < 1:
		return "less than a minute"
	case minutes < 60:
		return fmt.Sprintf("about %d min", minutes)
	case minutes < 24*60:
		return fmt.Sprintf("about %d h %d min", minutes/60, minutes%60/10*10)
	default:
		return "more than a day"
	}
}

var (
	// markup is what could format the text or make a link of it.
	markup     = regexp.MustCompile("[][*_`<>|~#\\\\.\\s]+")
	seasonName = regexp.MustCompile(`(?i)^(.+?) S(\d{1,2})(?:E(\d{1,3}))?\b`)
	filmName   = regexp.MustCompile(`^(.+) \(?((?:19|20)\d\d)\b`)
)

// readable turns the name of a release into a title, such as "Arrival (2016)", if it has the usual
// form.
func readable(name string) string {
	text := strings.TrimSpace(markup.ReplaceAllString(string(servarr.CleanText(name)), " "))
	if parts := seasonName.FindStringSubmatch(text); parts != nil {
		text = parts[1] + ", season " + strings.TrimPrefix(parts[2], "0")
		if parts[3] != "" {
			text += ", episode " + strings.TrimLeft(parts[3], "0")
		}
	} else if parts := filmName.FindStringSubmatch(text); parts != nil {
		text = parts[1] + " (" + parts[2] + ")"
	}
	if runes := []rune(text); len(runes) > maxName {
		text = string(runes[:maxName]) + "…"
	}
	return text
}
