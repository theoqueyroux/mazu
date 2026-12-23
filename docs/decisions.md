# Decisions

- Images come from home-operations where upstream has none that runs without root and s6.
- systemd-socket-proxyd holds each public port, so nothing of mazu runs while idle.
- `mazu run <service>` calls `docker compose up --wait` and stays while the container runs,
  about 10 MB, so that systemd sees a crash and restarts it.
- Containers use `restart: "no"`: with `on-failure` Docker restarted one by itself after an
  unclean shutdown.
- `StopWhenUnneeded` stops a service, then the daemon, so systemd orders stops and new starts.
- `mazu-settle.service` holds and releases the daemon at boot, since hosts enable Docker.
- Configuration lives in named volumes: images own them as non-root without a chown on the host.
- Units reset Docker's start counter before stopping it; its unit allows three starts a minute.
- `XDG_RUNTIME_DIR` is ignored: SSH and terminal multiplexers may point it elsewhere.
- `uninstall` removes all that mazu made and keeps downloads and videos. Only `--all` deletes those:
  after typed words, on the recorded disk, never through a link or into another mount.
- Sockets and services that need media are bound to its mount unit and `UpheldBy` it, so systemd
  closes them when the disk goes away and opens them when it returns, without polling.
- A marker file with an ID on the media disk tells the real disk from an empty mount point and from
  another disk. mazu creates markers but never writes to a file that exists.
- Only `install` restores a missing marker, and only in the same place of the filesystem whose UUID
  the first install recorded, so an empty mount point is never taken for an emptied directory.
- `install` creates a missing media directory only after the user saw on which disk it would be, or
  where the recorded location proves it. Without a terminal it prints the command instead.
- `install.sh` downloads the newest release, so that nobody needs Go or Nix to use mazu. In a clone
  it builds that clone, as only developers have one. It then starts `mazu install`, which asks and
  checks everything, and copies itself to `~/.local/bin` only after those checks.
- If the shell does not find `mazu`, `install` prints the line that fixes it and edits no file.
  The MCP command keeps the full path, as assistants and SSH may not read the PATH of the shell.
- GitHub Actions builds the binaries from a version tag. Their checksums, from the same release,
  find a broken download, not a hijacked release.
- `install.sh` never installs Docker: it prints Docker's commands for the distributions it knows.
- When the last connection ends, a hold unit keeps the service up until it reports being idle. MCP,
  `quality` and `indexer` end the same way, as waking a service can resume an old download.
- One account and one generated password serve every service; both stay in a file of mode 0600.
- Downloads are mounted through a CDI file: Compose cannot make a writable mount noexec.
- qBittorrent runs without the image's entrypoint, which falls back to a web UI without login.
- Uploading to a peer keeps qBittorrent awake, waiting for one does not; seeding ends at ratio 1.
- qBittorrent bans an address for a minute after 20 wrong logins, not an hour after 5, because
  every visitor shares one address with mazu itself.
- qBittorrent publishes no peer port, so it only connects outwards and nothing faces the network.
- Tailnet rules go through the Tailscale CLI, whose own API has no stability promise.
- Only a serve rule that is saved as ours and still points where mazu put it is removed.
  The same rule made by hand is accepted but never removed.
- A problem with Tailscale does not fail an install: the services work without it. Where only root
  may change its rules, mazu prints that command instead of asking for more rights. It remembers the
  rules that it could not remove, and repeats the command at each `install` until they are gone.
- An open connection to Jellyfin counts as use for `install` and `update`: it does not know of every
  player that streams a file.
- An uninstall forgets the tailnet and LAN choices: installing again starts on loopback only.
- Jellyfin listens on the one private address that leads to the router, not on all of them,
  which would include VPNs and public networks; `FreeBind` opens it before the network is up.
- `--tailscale` publishes only Jellyfin: requests and indexers go through MCP or the command line.
  `--requests`, or a yes to the question that `install` asks once, adds Radarr and Sonarr.
  The others stay behind an SSH tunnel, qBittorrent's on the same local port. `install` takes back
  the rule that earlier versions made for Prowlarr, or prints the command where it may not.
- API keys reach containers through `secrets/<service>.env` (0600), named by the Compose file.
  `docker inspect` shows them, to nobody but the user, who can read the files anyway.
- Sonarr, Radarr and Bazarr run as container root, which is the host user: they own the media.
- New library directories are open to read whatever the umask, since Jellyfin runs as another user;
  for one that exists and is closed, `install` prints the `chmod` instead of changing it.
- Sonarr and Radarr get one mount for downloads and library, so that imports are hardlinks.
- A held back or blocked queue item counts as idle; a stalled download counts as busy.
- Jellyfin's wizard runs once in a container without a network; the server refuses to start before.
- Jellyfin's official image runs unprivileged; a wrapper skips an ffmpeg probe that takes 1.5 s.
- Jellyfin scans as it wakes and watches the library while awake, so nothing has to notify it. It
  waits 5 seconds after a change instead of 60, as imports are hardlinks and complete at once.
- Jellyfin trusts no proxy headers; a paused film keeps it up for 30 minutes.
- `install` asks for the login, also to change it; without a terminal it generates one. It first
  finishes an interrupted change, since only some services may have the new login.
- `mazu mcp` uses the official MCP Go SDK, 2.4 MB for both protocol eras and elicitation.
- MCP downloads never monitor a title: Sonarr and Radarr would download more without asking.
- MCP refuses to download what the library has, because an import deletes the video it replaces.
- Prowlarr shares its indexers again each time Sonarr or Radarr wakes: it only does so by itself
  when an indexer changes, and they are asleep by then.
- Bazarr starts with English and two sites that need no account: YIFY for films and Subvault for
  episodes. Once it has a language profile, mazu never changes languages or sites again.
- Subtitles inside a video count: Bazarr looks for a file only when the language is missing.
- Sonarr's and Radarr's history says whether to wake Bazarr: watching downloads misses the ones
  that end while somebody still has the page open.
- `update` finds stable tags in the image's own registry and pins their digest, also when a
  registry rebuilt a version. `images.json`, a second Compose file, holds what each service runs.
- The images inside mazu are a minimum: `install` raises older services to it, with the same
  backup and rollback as `update`, and never lowers one, since databases only migrate forward.
- A new major version only comes with a new mazu, whose API calls and paths were tested on it.
- `update` waits 90 s for services in use, then skips them: a download may take days. Sonarr and
  Radarr take a minute after their start to know whether they are idle.
- An update replaces one service at a time; `update.json` exists until its container is healthy.
  After an interruption, `run` confirms a healthy one; `update` and `install` undo others.
- Backups are tar archives read through Docker, which sees the container's owners. The last three
  of each service stay in `~/.local/share/mazu/backups`; a failed update keeps none.
- `run` waits for a lock while its service is updated; once that has stopped, connections wait.
- A login never changes during an update, so a rollback cannot bring back an old login.
- `install` stops a service to apply changed files only when it is idle.
- A service that woke only for another one is checked before that one lets it sleep.
- Docker commands ignore the DOCKER_CONTEXT and COMPOSE_* of the shell: they could lead to root's
  daemon.
- The journal gets the status of a failed request, not its answer, which can repeat a password.
- MCP starts exactly the release the user agreed to: if a new search differs, nothing starts.
- FlareSolverr is the one service without a login, as it has none. It has no port on the host: a
  relay on the loopback of Prowlarr's container wakes it through a Unix socket and is the only way
  in. It shares a network with Prowlarr alone and runs its browser without any file of the host.
- Prowlarr calls it only for indexers with its tag, and only when Cloudflare stops a request. mazu
  tags those that Prowlarr's own definitions mark, again if the user removes the tag.
- Containers only use IPv4, whatever the host's Docker does by default: Cloudflare ties a solved
  challenge to the address, which Prowlarr and FlareSolverr have to share.
- Radarr and Sonarr get a profile of mazu's own, such as "1080p (mazu)", whose name puts it first
  on their pages. `install` only creates it, so what the user changes there stays.
- The size limit is absolute in Radarr. Sonarr gets it per minute of video, as an absolute one would
  refuse whole seasons.
- `quality` moves existing titles to that profile only if the user says so; that starts no download.
- `indexer add` takes only torrent sites that Prowlarr's own definitions name, never an address.
  mazu suggests none. An account is typed in a terminal, hidden, and never passes through MCP.
- MCP asks before each new indexer or change of quality; one yes is good for one change.
- An MCP download asks one form: quality, audio and subtitles. The answer is the yes. A client
  without forms gets the same choices as short texts, which it has to send back unchanged.
- Every choice in MCP is a form: the title or season if several fit, the download, the preference
  and a new indexer. No tool lists releases, as an assistant turns such a list into a table.
- Claude Code says that it shows forms under Remote Control too, but hides them, so there it counts
  as a client without forms and is told to use its own question tool.
- A title takes one form at most. What the user said with the request is filled in, and the rest
  with what they took the last time. If they said everything, it downloads without a form.
- If nothing fits the user's limits, the form offers what is outside them and says why.
- A title enters the library before the search, unmonitored, as Radarr and Sonarr search for nothing
  else. It leaves again if the user declines the form or nothing can be downloaded, unless another
  season of the series is there, on its way or still proposed.
- Radarr and Sonarr search, filter and rank; mazu only takes the first release with the quality and
  audio that the user chose. For that search the title has a profile that accepts every quality.
- If a finished download does not enter the library, MCP says why and what to do in texts of mazu's
  own, chosen by how the message of Radarr or Sonarr begins: the rest can repeat names that
  strangers chose. mazu imports nothing by itself that they refused.
- `status` writes each download for people, with a bar, as assistants show bare fields badly. The
  title comes from the release name, without characters that could format it or make a link.
- A search tells a video from a title that is only added: a declined or failed download can leave
  one without video. That takes one more request for each match that the library knows.
- For a season, a pack goes before better ranked single episodes if it brings more of the season.
- A choice of subtitles is a tag on the title, which Bazarr follows by itself after the import.
