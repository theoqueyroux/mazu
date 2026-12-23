# pira

Jellyfin, Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on one Linux server, wired
together, started on demand and stopped when idle.

pira is a Go command line tool and an MCP server. The services run in rootless Docker under systemd
user units. No indexers are included.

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

## MCP

```sh
claude mcp add --scope user pira -- ~/.local/bin/pira mcp
```

From another machine, the command is `ssh <server> .local/bin/pira mcp`. The tools search, download,
cancel, show progress, set the quality and add indexers. A download first asks for quality, audio
and subtitles. No tool deletes media.

## How it works

- systemd holds each port. The first connection starts Docker and the service behind it.
- A service stops once it reports being idle. Docker stops after the last one.
- `update` backs up a service first and restores the old version if the new one fails to start.
- Asleep, everything uses about 6 MiB of memory; waking Jellyfin takes about 3 s.

## Network

Services listen on loopback only; use an SSH tunnel, or run `pira install` with:

- `--tailscale` to publish Jellyfin and Prowlarr on your tailnet
- `--lan` to open Jellyfin to the local network

## Limits

- Anyone who can reach Jellyfin and knows the long ID of a video can stream it without a login.
- Imports are hardlinks, so a hijacked qBittorrent could change a film while it seeds.
- Another local user could take the port of a sleeping service and receive the password pira sends.
- An MCP client that cannot show forms asks you in its own words; pira cannot check that it did.
- A media disk mounted by hand also needs a line in `/etc/fstab`, so that systemd knows about it.

## Development

`nix develop -c scripts/check.sh` runs the checks, `scripts/e2e.sh` the end-to-end tests in a VM.
See [decisions](docs/decisions.md) and [performance](docs/performance.md).
