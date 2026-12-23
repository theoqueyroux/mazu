package mcp

import (
	"fmt"
	"slices"
	"strings"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

// obstacle is a reason why a finished download does not enter the library. Its texts are fixed,
// because what Radarr and Sonarr say can repeat names that strangers chose.
type obstacle struct {
	starts []string // How the messages of Radarr and Sonarr about it begin.
	why    string
	remedy string // With %s for the page that lists the downloads.
}

const (
	replaceIt = "Open %s, remove this download with the X in its row, and ask for the title again " +
		"with another quality or audio."
	importIt = "Open %s, click the person icon in the row of this download, and choose what it is."
)

// obstacles has the one to tell first at the top, as a download can meet several.
var obstacles = []obstacle{
	{
		starts: []string{"Caution: Found "},
		why:    "It holds a type of file that no video needs and that can be harmful.",
		remedy: "Do not open its files. " + replaceIt,
	},
	{
		starts: []string{"Not enough free space"},
		why:    "The media disk is too full.",
		remedy: "Free some space on it. If the download still does not move after a few minutes, " +
			"open %s and click the person icon in its row.",
	},
	{
		starts: []string{
			"Movie title mismatch", "Series title mismatch", "Found matching movie via grab history",
			"Found matching series via grab history", "Unable to import automatically",
			"Unable to parse", "Unknown Movie", "Unknown Series", "Invalid season or episode",
			"Unable to determine season",
		},
		why:    "Its name does not say clearly which film or episode it is.",
		remedy: importIt,
	},
	{
		starts: []string{
			"File is suspected multi-part file", "Single episode split into multiple files",
			"Single episode file contains all episodes",
		},
		why:    "It does not have exactly one video for each film or episode.",
		remedy: replaceIt,
	},
	{
		starts: []string{
			"Not an upgrade for existing", "Not a Custom Format upgrade",
			"Not a quality revision upgrade",
		},
		why:    "The library already has a version that is as good or better.",
		remedy: "Nothing is missing. To clear the list, open %s and use the X in its row.",
	},
	{
		starts: []string{
			"No files found are eligible for import", "Sample", "Unable to determine if file is a sample",
			"Invalid video file", "No audio tracks detected",
		},
		why:    "No complete video was found in it.",
		remedy: replaceIt,
	},
}

var otherObstacle = obstacle{
	why: "The reason is not one that mazu knows.",
	remedy: "Open %s and point at the icon of this download to read the reason. If it is the right " +
		"video, click the person icon in its row to import it.",
}

// explain says in plain words why item is not in the library, and what to do on which page.
func explain(item servarr.QueueItem, from Service) (why, remedy string) {
	found := otherObstacle
	if i := slices.IndexFunc(obstacles, func(o obstacle) bool { return o.stops(item) }); i >= 0 {
		found = obstacles[i]
	}
	return found.why, fmt.Sprintf(found.remedy, queuePage(from))
}

func (o obstacle) stops(item servarr.QueueItem) bool {
	for _, group := range item.Problems {
		for _, message := range group.Messages {
			if slices.ContainsFunc(o.starts, func(start string) bool {
				return strings.HasPrefix(string(message), start)
			}) {
				return true
			}
		}
	}
	return false
}

// queuePage prefers the address on the tailnet, which works on more devices than loopback.
func queuePage(from Service) string {
	const path = "/activity/queue"
	if len(from.Addresses) > 1 {
		return from.Addresses[1] + path
	}
	return from.Addresses[0] + path + " on the server"
}
