package cli

import "slices"

const usage = `usage: mazu <command> [options]

  install    set up or repair every service
  get        download a film or series
  ls         show the library and what is downloading
  cancel     stop a download that is not complete
  delete     delete a film or series of the library
  subtitles  show or change the subtitles of a title
  indexer    manage where to look for releases
  seed       choose whether complete downloads are shared
  status     show each service and its address
  up         start services on demand
  down       stop every service
  update     move mazu and every service to their newest versions
  mcp        connect an AI assistant
  uninstall  remove mazu, but keep your videos
             --all deletes them too

mazu <command> --help shows options and examples
`

// help is what each command says about itself. The commands of units have none.
var help = map[string]string{
	"install": `usage: mazu install [options]

Set up every service. Without options it asks once for what you have to choose.
Run it again to repair mazu; it keeps your choices.

  --media <folder>  for downloads and videos; with it, install asks nothing
  --login           type your own user name and password, now or later
  --lan             open Jellyfin to your local network
  --tailscale       publish Jellyfin on your tailnet
  --requests        with --tailscale, also Radarr and Sonarr, to use mazu without AI

=false turns one of the last three off again.

examples    mazu install --media /mnt/hdd/mazu
            mazu install --login
            mazu install --lan=false
`,
	"get": `usage: mazu get <title> [options]

Download a film or series. It shows what it found and asks before it starts.
"change torrent" lists what the indexers have, with the indexer and who made each release. Quality,
codec and audio are chosen there: type "4k", "x265" or "french" to see only those. Seeders are what
the indexer says, and with "now" what the trackers say at this moment.

Typing filters a list, such as "c411 x265", also by what only "show all" shows. The number of a
line marks that line. Enter chooses it and Esc goes back.

  --quality <quality>      720p, 1080p or 4K
  --audio <language>       such as English, or Any
  --subtitles <languages>  one or several, such as "English, French", or "As set in Bazarr"
  --season <number>        of a series; 0 has the specials
  --episodes <numbers>     only these, such as 1,2

examples    mazu get His Girl Friday
            mazu get His Girl Friday --quality 1080p --subtitles "English, French"
            mazu get The Beverly Hillbillies --season 1
`,
	"ls": `usage: mazu ls [<text>] [options]

Show the films and series in the library, then each download and its state.
With a text, show only the names that contain it.

It reads the files, so services only wake for a download that is paused or waits.

  --follow  keep the list up to date until every download is done; Ctrl+C only closes it

examples    mazu ls
            mazu ls friday
            mazu ls --follow
`,
	"cancel": `usage: mazu cancel <title>

Stop a download that is not complete and delete what is there of it. The library stays as it is.
Part of the name that mazu ls shows is enough. If several downloads match, it asks which one.

Sonarr looks again for the episodes of a series that you follow.

examples    mazu cancel His Girl Friday
            mazu cancel "The Beverly Hillbillies, season 1, episode 2"
`,
	"delete": `usage: mazu delete <title>

Delete a film or a whole series: its videos, its downloads and its place in the library.
It shows what goes and how much space comes back, and asks before it deletes for good.
Part of the title is enough. If several match, it asks which one.

A download that has other videos too stays, and mazu says so.
mazu cancel stops a download and leaves the library as it is.

examples    mazu delete His Girl Friday
            mazu delete The Beverly Hillbillies
`,
	"subtitles": `usage: mazu subtitles <title> [options]

Show which subtitles a title of the library has and which are missing.
--add and --remove change its languages and keep the others. They delete no file.

  --add <languages>     one or several, such as "English, French"
  --remove <languages>  stop looking for these
  --replace <language>  pick another subtitle; the old one goes once the new one is there
  --season <number>     with --replace, for a series
  --episode <number>    the same; without these two, it asks

examples    mazu subtitles His Girl Friday
            mazu subtitles His Girl Friday --add French
            mazu subtitles His Girl Friday --replace English
            mazu subtitles The Beverly Hillbillies --add "English, French" --remove German
`,
	"indexer": `usage: mazu indexer <command>

Manage the sites where mazu looks for releases. To add one, take two steps:

  1. mazu indexer search <text>  find an indexer and its name
  2. mazu indexer add <name>     add it with that name; asks for your account if it needs one

Without a text, search shows every indexer that you can add, which are hundreds.

  --public   only those that need no account
  --private  only those that need one

And for those that you added:

  mazu indexer list              show only yours
  mazu indexer test <name>       check that one still works
  mazu indexer remove <name>     stop using one

examples    mazu indexer search --public
            mazu indexer search french --private
`,
	"seed": `usage: mazu seed [on|off]

Show or change whether complete downloads are shared with others. It is off until you turn it on.

  on   share each one until it sent as much as it received, or for a week without activity;
       qBittorrent stays awake meanwhile
  off  stop each one once it is complete, and remove it once it is in the library

On holds for the downloads that are still there and for new ones. The library stays as it is.
Private indexers can suspend accounts that do not seed.

examples    mazu seed
            mazu seed on
`,
	"status": `usage: mazu status

Show each service, its state and its address. It wakes none of them.
`,
	"up": `usage: mazu up

Listen for connections and start services on demand, also after a reboot.
`,
	"down": `usage: mazu down

Stop every service now, even while somebody is watching, and stop listening.
mazu up turns them on again.
`,
	"update": `usage: mazu update [dev]

Move mazu to its newest release, then every service to its newest version. Your login, choices and
videos stay. Services in use keep their version; run it again later.
If a new version does not work, the old one comes back with its settings.

  dev  the newest development version of mazu; mazu update leaves it once a newer release is out

examples    mazu update
            mazu update dev
`,
	"mcp": `usage: mazu mcp

Let an AI assistant search and download, over standard input and output.
The assistant runs it; you only connect it once.

examples    claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
            codex mcp add mazu -- ~/.local/bin/mazu mcp
`,
	"uninstall": `usage: mazu uninstall [--all]

Remove mazu and everything it made except your downloads and videos. It asks first.

  --all  delete those too
`,
}

// helpFor returns the help that args ask for, or nothing if they are a command to run.
func helpFor(args []string) string {
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		return usage
	}
	asks := func(arg string) bool { return slices.Contains([]string{"-h", "-help", "--help"}, arg) }
	switch {
	case args[0] == "help":
		return help[args[1]]
	case asks(args[0]):
		return usage
	case slices.ContainsFunc(args[1:], asks):
		return help[args[0]]
	}
	return ""
}
