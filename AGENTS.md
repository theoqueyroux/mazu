# Working on mazu

Notes for coding agents and contributors. To install mazu for a user, follow
[docs/agent-install.md](docs/agent-install.md) instead.

mazu is a Go command line tool and MCP server for Linux and macOS. It installs Jellyfin, Sonarr,
Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr, starts each when something connects to it
and stops it when it is idle. On Linux they run in rootless Docker under systemd user units; on
macOS, in Docker Desktop under an agent of mazu, with Jellyfin outside Docker.

The rules below and the comments in the code say why things are as they are. Keep them right when
you change behavior, the README when installing changes, and the usage text in `internal/cli` when
commands or options do.

## Build and check

```sh
CGO_ENABLED=0 go build                     # gives ./mazu
nix build                                  # gives ./result/bin/mazu
./install.sh                               # builds and installs this clone, uncommitted changes too
nix develop -c scripts/check.sh            # every check a commit must pass
nix develop -c go test ./internal/mcp      # one package
git config core.hooksPath scripts/hooks    # run the checks before each commit
```

`check.sh` runs gofmt, nixfmt, shellcheck, go vet, staticcheck and the tests with the race detector,
and limits lines to 100 characters. Nix only sees files that git tracks, so `git add` new ones
before you build. A change of Go dependencies also needs a new `vendorHash` in `nix/package.nix`.

## Test

Day to day, run the Go tests and use what you changed: call the command or MCP tool and read what it
prints. That needs no VM. Before each public version, or when the maintainer asks, run
`scripts/e2e.sh` once: every end-to-end test in a new VM, in about 8 minutes.

There are few tests on purpose. Keep one only for the main path, or for what could delete videos,
leak a password, expose a service or break an install or update. Never test trivial code.

### In a VM

Never test `install`, `./install.sh`, `update`, `down` or `uninstall` on the machine you work on:
they change its services, and `uninstall --all` deletes videos. Use the disposable VM, which needs
Nix and KVM:

```sh
export MAZU_VM_DIR=~/.cache/mazu-vm-mine MAZU_VM_PORT=2230
scripts/vm.sh up
scripts/vm.sh copy result/bin/mazu mazu
scripts/vm.sh ssh './mazu install --media /mnt/media/mazu'
scripts/vm.sh down                         # then delete $MAZU_VM_DIR
```

- `MAZU_VM_NAME=vm-tailnet` starts a VM with a tailnet of its own.
- Also try installs under `umask 0007`: files that containers read need their mode set explicitly.

## Layout

| Path | Content |
| --- | --- |
| `internal/cli` | arguments and usage text |
| `internal/manage` | every operation: install, update, uninstall, access, hold, run, indexer, get |
| `internal/mcp` | the MCP server, and `get`, `ls` and `subtitles`, which make the same requests |
| `internal/stack` | the services; `files/` has the Compose file, images and unit templates |
| `internal/supervisor` | starts, holds, schedules and stops services; the rest of mazu asks here |
| `internal/agent` | what systemd does on Linux, for macOS: doors, holds and checks |
| `internal/systemd`, `docker`, `host` | the machine: units, the rootless daemon, requirements |
| `internal/servarr` | Sonarr, Radarr and Prowlarr |
| `internal/jellyfin`, `qbittorrent`, `bazarr` | the other services |
| `internal/api`, `activity` | HTTP client; busy or idle |
| `internal/media` | disk checks, the marker file, what the folder has, erasing |
| `internal/config`, `files` | saved choices and secrets; atomic writes |
| `internal/style` | labels, tables and dim text in the terminal |
| `internal/terminal` | what is typed: hidden while mazu works, heard at a question |
| `internal/solver` | the relay that wakes FlareSolverr |
| `internal/tailscale` | serve rules |
| `internal/image`, `releases` | image registries; the versions of mazu itself |
| `install.sh` | installs the newest release, or the clone it lies in |
| `.github/workflows/release.yml` | builds and publishes the binaries for a version tag |
| `nix/`, `scripts/`, `test/` | package and VMs; checks; end-to-end tests and their fake indexer |

## Rules

**Media**
- Never use sudo, chown, reformat or move the user's media. Only `uninstall --all` deletes all of
  it, and `delete` one title, both only once the user confirmed in a terminal.
- `delete` works through Radarr or Sonarr and qBittorrent, never by path. A download that may have
  videos of another title stays.
- The `.mazu` marker holds the ID of the disk. If it is missing or different, refuse; only `install`
  restores one, after the checks in `internal/media`.
- A copy of the disk has the marker too. `install` asks before it accepts one, and refuses it with
  `--media` or where nobody can answer.
- Imports are hardlinks, so downloads and library stay on one filesystem and in one mount.
  qBittorrent never sees the library.

**Docker and systemd**
- Use only the user's own daemon, rootless on Linux, addressed explicitly, never the shell's
  Docker context.
- The named volumes hold the settings of the services. Never remove them outside `uninstall`.
- Touch only units, containers and rules that mazu made.
- A service lives while its proxy, hold or check unit needs it (`StopWhenUnneeded`). FlareSolverr
  only wakes through its socket.
- Complete downloads stop unless the user wants seeding. Only the limit of the categories says so:
  Radarr and Sonarr read the one for all, and at 0 would move files instead of linking them.
- After an import, Radarr and Sonarr remove the download, never mazu: they know if it is complete.
- With seeding on, qBittorrent stays up while anything is shared, also after a reboot.
- Unknown activity counts as busy. `install` and `update` leave busy services alone.
- Radarr and Sonarr stay up for their own downloads only, and not while others get their copy.
- An update backs up and replaces one service at a time; `update.json` lets a later run undo it.
- `mazu update` has the new mazu set up the installation while the old one waits, and returns to
  the old one if that fails. `backups/mazu` holds both until then. No service changes its version
  before the new mazu has proved itself.
- Versions of mazu run `set-up-update` and `update-services` of each other and share the record in
  `backups/mazu/update.json`: keep their names and meaning.
- mazu never updates itself unasked. `mazu status` only says that a release is out, asks GitHub at
  most once a day and sends nothing about the user.
- Never lower the version of a service: databases only migrate forward. A new major version needs a
  new mazu, tested on it.
- Prowlarr shares its indexers again whenever Sonarr or Radarr wakes, as they sleep through changes.
- Commands that change the installation take `lockOperation`; whatever starts or replaces one
  container takes `lockService`.

**macOS**
- Files that end in `_darwin.go` and `_linux.go` hold what differs; everything else is for both.
  `check.sh` compiles for both, and only a Mac can run the rest.
- launchd starts one agent, `mazu agent`, which listens and starts services. Commands ask it through
  a socket that only the user can open. A new version takes over once nobody is connected.
- Jellyfin runs outside Docker, for the video hardware, in a sandbox that cannot write to the media
  or read mazu's secrets. It outlives the agent; the lock on `jellyfin/running` tells if it is up.
- Its version is in `native_darwin.go`, next to `images.json`: raise both together.
- mazu opens Docker Desktop when a service needs it and never closes it. If the user closes it,
  nothing opens it again until somebody connects.

**Secrets and untrusted text**
- `config.json`, `password` and `secrets/*.env` have mode 0600. No secret goes into git, the Compose
  file, logs, the Nix store or MCP output.
- What a service answers to a failed request can repeat a cookie or password. No error shows it, in
  the terminal or over MCP: say in mazu's own words what is known.
- Release names and other text from indexers are untrusted. MCP returns them only in fields that
  start with `untrusted_`.

**Network**
- Services listen on loopback unless the user chooses `--lan` or `--tailscale`.
- `--lan` opens Jellyfin on the one address that leads to the router: others can be VPNs or public.
- qBittorrent publishes no peer port, and bans an address only for a minute after 20 wrong logins,
  because every visitor shares one address with mazu itself.
- For Tailscale use `serve`, never Funnel. Remove only rules that are recorded as mazu's and still
  look as mazu made them. Where only root may change them, print the command and do not fail.
- `--tailscale` publishes only Jellyfin; `--requests` adds Radarr and Sonarr.

**MCP**
- One short question before every download, even if the user said everything: title, quality, audio
  and subtitles, filled in so that a yes is enough. A typed change is a yes to the rest. None after
  it if that exists, and one for several seasons together.
- The assistant asks, with the text from mazu, for every client. Use no elicitation forms: some
  clients accept them but show nothing, and the call hangs.
- One fact per line in what users read, in aligned columns. No decoration and no filler.
- Never show a list of releases, and offer nothing that deletes media.
- Add titles unmonitored, or Radarr and Sonarr download more without asking. Only `follow`, when the
  user asks for it, monitors a series, and only what airs from then on.
- Refuse what the library has: an import deletes the video it replaces.
- Offer a dub only to a user who names its audio. Otherwise the original language wins, and "show
  all" has the dubs last. A release that says "MULTi" has the original too: mazu tells Radarr and
  Sonarr so for each indexer, or they take it for a dub.
- Start exactly the release that the user agreed to. If a new search differs, start nothing.
- Say in mazu's own words why an import failed: messages of Radarr and Sonarr repeat release names.
- Each conversation has a process of its own: share through `Lock` and `Claim`, not a mutex.
- Quality belongs to one title: each request asks once, a series keeps the answer for new episodes,
  and no setting covers all titles. Built-in size limits stop absurd releases without a question.
- No Blu-ray, remuxes included, or one codec, only if the user says so, and never a question about
  it. The title keeps it; if nothing is like that, say what is missing and start nothing.
- In the terminal, "change torrent" lists the torrents of the search that was made, each with
  its indexer and release group. The first question shows only the current one, without the
  group. Radarr and Sonarr choose what is best; add no ranking of mazu's own. Show as unknown
  what a release does not tell. One line stands for several torrents only if no single one
  has as many episodes.
- Quality, codec, source and audio have no menu in the terminal: typing in that list filters by
  them. So a line names its audio unless that is only the original, and above the list stands how
  many torrents 4K, 1080p and 720p have. A dub is never the one to start with, unless the user said
  its audio, and picking it counts as asking for its language.
- That list is short, with the best of each indexer and quality. "show all" adds the rest, and last
  what Radarr or Sonarr refuse but can import, with the reason, and then what has no seeders. It
  says how many are left out and why. Typing filters all of them from the start.
- Indexers can tell old seeders. While that list is open, mazu asks the trackers about the lines on
  the screen, and "now" marks their answers. No line moves and nothing waits for it. Every
  public indexer gets them, and no private one. Prowlarr keeps the pause that a site wants: never
  go around it.
- An anime is one to Sonarr too, by its genre, or it finds only releases with a season in the name.
- A codec or source picked there is for that download. What the title keeps to since a request of
  an assistant comes first.
- Subtitles belong to one title too, in one or several languages. Bazarr follows one tag per title,
  so each set of languages has a tag and a profile. Adding a language keeps the others, and the
  question about another season starts with those of the series.
- Only the terminal replaces a subtitle, never a tool. The old one stays until the new one is there,
  and Bazarr blocks it. Its blacklist deletes a file too, so mazu gives the old one a second name.
- A language that was asked for may have no subtitles anywhere. Call them found only if Bazarr has
  the file or the track, and else still searching or not found.
- New indexers need the user's yes. Accounts and passwords never pass through it.

**Scope**
- Never suggest or include an indexer, and add no VPN support.
- `install --media <path>` asks nothing, so that an assistant can run it or hand it over. By hand,
  `install` asks once for the folder, the login and, with Tailscale there, whether to use it;
  the user name has no default, and Enter takes that of the others. Every other choice is an
  option, and a rerun keeps them all. If the disk of the folder may not be mounted, the first
  refuses and the second asks.
- `install` never installs Docker and never edits a shell file; it prints the command instead.
- Binaries come only from the release workflow: for a tag such as `v0.1.0`, and for each push to
  `master` as the prerelease `dev`, which `mazu update dev` installs. Never upload one by
  hand. Keep its actions pinned by commit and its permissions minimal.

## Output

What commands print, and what the guides tell an agent to say:

- One idea per screen. Say what happened and what comes next, then stop.
- Aligned columns, one fact per line. A paragraph is for a warning or for help.
- Lowercase for labels, headings, states, progress, questions, options and results, without a period
  at the end. Services are lowercase too. Titles, languages, sites and units keep their capitals;
  help and warnings about videos or disks are sentences.
- Headings and labels are dim and nothing else has a color. `internal/style` writes both, as plain
  text wherever an output is no terminal or `NO_COLOR` is set.
- A command that changes something says so when it is done.
- Text for assistants is worded for them. What the terminal shares with MCP has to fit people too.
- Show a command rather than explain it.
- What is typed while mazu works neither shows nor answers a later question. Ask through `prompt`,
  which sees to that, and never read standard input directly.
- `prompt.pick` is a list to move in and filter; without a terminal it is the plain `choose`. It
  shows a long line whole or at least when marked, as the reason of a refusal is at its end.
- Ask only what has no safe default. Fill in the rest, and let the user type what to change.
- No emoji, banners, slogans or exclamation marks.
- Do not alarm. Warn only when the user could lose videos or access, or has something to do.
- Never shorten a warning so far that the risk or the command is lost.

```
mazu is ready

jellyfin    http://127.0.0.1:8096  (only on this machine)
videos      /mnt/hdd/mazu
password    cat ~/.local/share/mazu/password

next        mazu install --login        choose your own password
            mazu indexer search <text>  first: find an indexer and its name
            mazu indexer add <name>     then: add it with that name
```

## Changing code

- Look at every caller of what you change, and fix the same bug in all of them.
- Fix the cause. A sleep, retry or ignored error needs a comment that says why nothing else works.
- Run it or read its source to learn how systemd, Docker or a service behaves; do not guess.
- Assume a kill after any line: save what comes next first, so that a rerun can finish or undo it.
- Try deleting code before adding any. A new option needs a user whom no default can serve.
- Add an interface, helper or package at its second real use, not before.
- An error says what failed and, if the user can fix it, the command that does.
- Call something faster or smaller only with numbers from before and after, measured the same way.
  Asleep, all of it takes about 6 MiB (`scripts/idle-memory.sh <uid>`); Jellyfin wakes in about 3 s.
  Bazarr, with all it needs, wakes in about 4 s.

## Commits

- Write code, docs and messages in English. The subject is a short imperative sentence.
- A commit does one thing. If the diff does not show why, the message body says it.
- Sign every commit. If signing fails, leave the work uncommitted and say so.
- No co-author lines and no mention of AI tools as authors, in commits or files.
- Do not push, tag, release or rewrite history unless the maintainer asks.
