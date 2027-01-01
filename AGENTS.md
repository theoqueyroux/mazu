# Working on mazu

Notes for coding agents and contributors. To install mazu for a user, follow
[docs/agent-install.md](docs/agent-install.md) instead.

These are the rules that the code alone does not tell. Comments in the code explain the rest: read
those around what you change, and keep them, the README and the usage text in `internal/cli` right.
`internal/mcp` also has the terminal's `get`, `ls` and `subtitles`.

## Check and test

- `nix develop -c scripts/check.sh` must pass before each commit. Then use what you changed and read
  what it prints.
- `git add` new files before `nix build`. A change of Go dependencies needs a new `vendorHash` in
  `nix/package.nix`.
- Never test `install`, `./install.sh`, `update`, `down` or `uninstall` on the machine you work on:
  use the disposable VM of `scripts/vm.sh`. Try installs under `umask 0007` too: files that
  containers read need their mode set explicitly.
- Run `scripts/e2e.sh` before each public version, or when the maintainer asks.
- Keep a test only for the main path, or for what could delete videos, leak a password, expose a
  service or break an install or update.

## Videos

- Never use sudo, chown, reformat or move the user's media. Only `uninstall --all` deletes all of
  it, and `delete` one title, both only once the user confirmed. No MCP tool deletes media.
- Delete through Radarr or Sonarr and qBittorrent, never by path. Keep a download that may have
  videos of another title. After an import, Radarr and Sonarr remove the download, never mazu.
- Refuse to download what the library has: an import deletes the video it replaces.
- If the `.mazu` marker of the disk is missing or different, refuse. Only `install` restores one or
  accepts a copy of the disk, after its checks, and a copy only if the user agrees in a terminal.
- Imports are hardlinks: downloads and library stay on one filesystem and in one mount. qBittorrent
  never sees the library.

## Secrets and network

- `config.json`, `password` and `secrets/*.env` have mode 0600. No secret goes into git, the Compose
  file, logs, the Nix store or MCP output.
- Never show what a service answers to a failed request: it can repeat a password or release name.
  Say in mazu's own words what is known.
- Text from indexers is untrusted. MCP returns it only in fields that start with `untrusted_`.
- Services listen on loopback. `--lan` opens only Jellyfin, on the one address that leads to the
  router. `--tailscale` publishes Jellyfin, and `--requests` adds Radarr and Sonarr, all through
  `serve`, never Funnel.
- qBittorrent publishes no peer port, and bans only briefly, as all visitors share one address.
- On macOS, Jellyfin runs in a sandbox that cannot write to the media or read mazu's secrets.

## Services and updates

- Use only the user's own Docker daemon, rootless on Linux, never the shell's Docker context.
- Touch only units, containers and Tailscale rules that mazu made. Never remove the named volumes,
  which hold the settings, except in `uninstall` or to restore a backup.
- Unknown activity counts as busy, and `install` and `update` leave busy services alone.
- Take `lockOperation` to change the installation and `lockService` to start or replace a container.
  Each MCP conversation is a process: share through `Lock` and `Claim`, not a mutex.
- Assume a kill after any line: save what comes next first, so that a rerun can finish or undo it.
- Versions of mazu run `set-up-update` and `update-services` of each other and share
  `backups/mazu/update.json`: keep their names and meaning.
- Never lower the version of a service: databases only migrate forward. A new major version needs a
  new mazu, tested on it. Raise Jellyfin for Docker and for macOS together.
- mazu never updates itself unasked. It asks GitHub for a release at most once a day and sends
  nothing about the user.
- If the user closes Docker Desktop, open it again only when somebody connects.

## Product decisions

- Never suggest or include an indexer, and add no VPN support. A new indexer needs the user's yes,
  and its account or password never passes through MCP.
- `install --media <path>` asks nothing, and refuses if the disk may not be mounted. By hand,
  `install` asks once for the folder, the login and Tailscale; everything else is an option that a
  rerun keeps. It never installs Docker or edits a shell file, but prints the command.
- One short question before every download, even if the user said everything, and none after it. It
  is filled in, so that a yes is enough, and covers several seasons. A typed change is a yes to the
  rest.
- The assistant asks it, with mazu's text. Use no elicitation forms: some clients hide them, and the
  call hangs. MCP never shows a list of releases.
- Start exactly the release that the user agreed to, or nothing.
- Add titles unmonitored. Only `follow`, when the user asks for it, monitors a series.
- Quality and subtitle languages belong to one title: no setting covers all.
- Exclude Blu-ray or keep to a codec only if the user says so, without a question about it. If
  nothing fits, say so and start nothing.
- The original audio wins, unless the user names or picks a dub.
- Radarr and Sonarr choose what is best: add no ranking of mazu's own. The terminal's list of
  torrents is filtered by typing and gets no menus.
- Ask trackers about the seeders of public indexers only, and never go around the pause that
  Prowlarr keeps for a site.
- Only the terminal replaces a subtitle, and the old one stays until the new one is there. Call
  subtitles found only if Bazarr has them.

## Output

- One idea per screen: what happened and what comes next. Show a command rather than explain it.
- Aligned columns, one fact per line. Sentences are for help and for warnings about videos or disks.
- The rest is lowercase, services too, without a period at the end. Titles, languages, sites and
  units keep their capitals.
- `internal/style` dims headings, labels and keys. No other color, emoji, banners, slogans or
  exclamation marks.
- Ask through `prompt`, never read standard input directly. Ask only what has no safe default.
- Warn only when the user could lose videos or access, or has something to do. Never shorten a
  warning so far that the risk or the command is lost.
- An error says what failed and, if the user can fix it, the command that does.

## Code and commits

- Fix the cause, in every caller. A sleep, retry or ignored error needs a comment that says why
  nothing else works.
- Do not guess how systemd, Docker or a service behaves: run it or read its source.
- Try deleting code before adding any. A new option needs a user whom no default can serve; an
  interface, helper or package needs a second real use.
- Call something faster or smaller only with numbers from before and after, measured the same way.
- Write code, docs and messages in English. A commit does one thing, with a short imperative
  subject, and a body that says why if the diff does not.
- Sign every commit. If signing fails, leave the work uncommitted and say so.
- No co-author lines and no mention of AI tools as authors, in commits or files.
- Do not push, tag, release or rewrite history unless the maintainer asks. Binaries come only from
  the release workflow: keep its actions pinned by commit and its permissions minimal.
