# mazu

mazu installs Jellyfin, Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on a Linux
server and runs them as one thing. It is a Go command line tool and an MCP server. The services run
in rootless Docker under systemd user units.

**Why?** A home media server does nothing most of the day, but these services normally run all the
time, and you have to copy API keys between them before they work together. mazu does the wiring,
starts a service when something connects to it, and stops it when it is idle. With everything
asleep, Docker is stopped too and about 6 MiB of memory is in use. Waking Jellyfin takes about 3 s.

**Status:** v0.1.0 is the first release. It was tested on x86-64 NixOS. Other distributions with
systemd should work, and there is a program for ARM64, but neither has been tested yet.

mazu comes with no indexers and suggests none. You add your own.

## Requirements

- Linux with systemd, including `systemd-socket-proxyd`, on x86-64 or ARM64
- [Rootless Docker](https://docs.docker.com/engine/security/rootless/) with the Compose plugin
- ext4, XFS or Btrfs for downloads and videos

The install checks the host and prints the commands for what is missing. It never runs `sudo` and
never installs Docker.

On NixOS:

```nix
virtualisation.docker.rootless.enable = true;
users.users.<you>.linger = true;
```

## Install

### With an AI agent

Tell an agent that can run commands on the server, such as Claude Code or Codex:

> Follow https://github.com/theoqueyroux/mazu/blob/master/docs/agent-install.md to install mazu.

It asks where to keep the videos and who may reach them, and shows you every `sudo` command before
it runs. You type the password yourself, in your own terminal.

### With one command

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh
```

This downloads the newest release as one prebuilt program, compares it with its checksum and runs
`mazu install`. That asks for a media directory and one login for the services, copies mazu to
`~/.local/bin` and prints the addresses. If your shell does not find `mazu` there, it also prints
the line that fixes that. Options go at the end: `| sh -s -- --media /mnt/media`.

Run it again to upgrade mazu. Then add an indexer:

```sh
mazu indexer search <text>
mazu indexer add <name>
```

### From source

```sh
git clone https://github.com/theoqueyroux/mazu
cd mazu
./install.sh
```

In a clone, the same script builds that clone, uncommitted changes included, with Nix or with Go
1.21 or newer. It takes the same options.

## Commands

```
mazu install [--media <path>]    set up, repair or change the login
mazu status                      state and address of each service
mazu up | down                   start or stop listening; down stops every service
mazu update                      update the services, not mazu itself
mazu quality [1080p 15GB]        show or set the best quality and size
mazu indexer <command>           search, add, list, test, remove
mazu mcp                         MCP server on standard input and output
mazu uninstall [--all]           remove mazu; --all deletes downloads and videos too
```

`update` skips services in use. It backs up each one first and restores the old version if the new
one fails to start.

## MCP

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
```

From another machine, the command is `ssh <server> .local/bin/mazu mcp`. Then ask for a film or a
season:

- A search says what you already have. mazu never downloads over a video in the library.
- One form asks for quality, audio and subtitles, with what you said already filled in. If you said
  all three, the download starts without a form. Radarr or Sonarr pick the release.
- Ask how it is going and you get a progress bar, the size, the speed and the time left. If a
  finished download cannot enter the library, it says why and what to do.

```
Arrival (2016)
- ▓▓▓▓▓░░░░░░░ 42%, downloading
- 3.4 GB of 8.1 GB at 11.2 MB/s, about 7 min left
```

The tools can also cancel an unfinished download, set the quality and add indexers that need no
account. A new quality or indexer needs your yes. No tool deletes videos from the library.

## Network

Services listen on loopback only. Use an SSH tunnel, or run `mazu install` with:

- `--lan` to open Jellyfin to the local network
- `--tailscale` to publish Jellyfin on your tailnet
- `--tailscale --requests` to publish Radarr and Sonarr there too, to request titles without an AI

A later install keeps these. `--lan=false` turns one off, and so on.

## Limits

- Anyone who can reach Jellyfin and knows the long ID of a video can stream it without a login.
- Imports are hardlinks, so a hijacked qBittorrent could change a film while it seeds.
- Another local user could take the port of a sleeping service and receive the password mazu sends.
- An MCP client that cannot show forms asks you in its own words; mazu cannot check that it did.
- MCP requests a film or a whole season, not a single episode.
- `down` and `uninstall` stop the services at once, even while somebody is watching.
- A media disk mounted by hand also needs a line in `/etc/fstab`, so that systemd knows about it.
- The checksum finds a broken download, not a hijacked release: both come from the same place.

## Development

Start with [AGENTS.md](AGENTS.md), for people too. `nix develop -c scripts/check.sh` runs the
checks and `scripts/e2e.sh` the end-to-end tests in a VM. The reasons behind the design are in
[decisions](docs/decisions.md), the measurements in [performance](docs/performance.md).
