# pira

pira installs Jellyfin, Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on a Linux
server and runs them as one thing. It is a Go command line tool and an MCP server. The services run
in rootless Docker under systemd user units.

**Why?** A home media server does nothing most of the day, but these services normally run all the
time, and you have to copy API keys between them before they work together. pira does the wiring,
starts a service when something connects to it, and stops it when it is idle. With everything
asleep, Docker is stopped too and about 6 MiB of memory is in use. Waking Jellyfin takes about 3 s.

**Status:** new. The end-to-end tests run on x86-64 NixOS in a VM. Other distributions with systemd
should work, but nobody has tested them yet.

pira comes with no indexers and suggests none. You add your own.

## Requirements

- Linux with systemd, including `systemd-socket-proxyd`
- [Rootless Docker](https://docs.docker.com/engine/security/rootless/) with the Compose plugin
- Go 1.21 or newer, or Nix, to build
- ext4, XFS or Btrfs for downloads and videos

`pira install` checks the host and prints the command for what is missing. It never runs `sudo`.

On NixOS:

```nix
virtualisation.docker.rootless.enable = true;
users.users.<you>.linger = true;
```

## Install

There are no binaries to download. Build from a clone:

```sh
git clone https://github.com/theoqueyroux/pira
cd pira
CGO_ENABLED=0 go build    # or: nix build
./pira install            # or: ./result/bin/pira install
```

It asks for one login for the services, copies itself to `~/.local/bin` and prints the addresses.
To upgrade pira later, pull, build and install again.

Then add an indexer:

```sh
pira indexer search <text>
pira indexer add <name>
```

## Installing with an agent

Give [docs/agent-install.md](docs/agent-install.md) to an AI agent on the server. It asks what it
needs and sets up pira with you.

## Commands

```
pira install [--media <path>]    set up, repair or change the login
pira status                      state and address of each service
pira up | down                   start or stop listening; down stops every service
pira update                      update the services, not pira itself
pira quality [1080p 15GB]        show or set the best quality and size
pira indexer <command>           search, add, list, test, remove
pira mcp                         MCP server on standard input and output
pira uninstall [--all]           remove pira; --all deletes downloads and videos too
```

`update` backs up each service first and restores the old version if the new one fails to start.

## MCP

```sh
claude mcp add --scope user pira -- ~/.local/bin/pira mcp
```

From another machine, the command is `ssh <server> .local/bin/pira mcp`. The tools search, download,
cancel, show progress, set the quality and add indexers. Before a download you choose the quality,
audio and subtitles, unless your request already said all three. No tool deletes media.

## Network

Services listen on loopback only. Use an SSH tunnel, or run `pira install` with:

- `--tailscale` to publish Jellyfin on your tailnet, and `--requests` with it for Radarr and Sonarr,
  to request titles without an AI assistant
- `--lan` to open Jellyfin to the local network

## Limits

These are known, and you should know them too:

- Anyone who can reach Jellyfin and knows the long ID of a video can stream it without a login.
- Imports are hardlinks, so a hijacked qBittorrent could change a film while it seeds.
- Another local user could take the port of a sleeping service and receive the password pira sends.
- An MCP client that cannot show forms asks you in its own words; pira cannot check that it did.
- A media disk mounted by hand also needs a line in `/etc/fstab`, so that systemd knows about it.

## Development

`nix develop -c scripts/check.sh` runs the checks, `scripts/e2e.sh` the end-to-end tests in a VM.
The reasons behind the design are in [decisions](docs/decisions.md), the measurements in
[performance](docs/performance.md).
