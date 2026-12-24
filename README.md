<p align="center">
  <img src="assets/mazu-banner.svg" width="600" alt="Mazu, goddess of the sea">
</p>

# mazu

mazu installs Jellyfin, Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on a Linux
server, connects them to each other, starts each one when it is used and stops it when it is idle.
Asleep, all of it takes about 6 MiB of memory. An MCP server lets an AI assistant request films and
series.

I made this app so you can exercise your freedom to watch. You pay for four services to watch two or
three films or series, and you still can't watch the other five you want, because for those you need
the 4+1.

It is one Go program. The services run in rootless Docker under systemd user units. No indexers are
included: you add your own.

## Requirements

- Linux with systemd, on x86-64 or ARM64. Only x86-64 NixOS has been tested so far.
- [Rootless Docker](https://docs.docker.com/engine/security/rootless/) with the Compose plugin
- ext4, XFS or Btrfs for the videos

On NixOS:

```nix
virtualisation.docker.rootless.enable = true;
users.users.<you>.linger = true;
```

## Install

Tell an AI agent on the server:

> Follow https://github.com/theoqueyroux/mazu/blob/master/docs/agent-install.md to install mazu.

Or do it yourself. This downloads the newest release; run it again to upgrade:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh
```

Or build it, with Nix or Go: clone this repository and run `./install.sh`.

Then add an indexer with `mazu indexer search <text>` and `mazu indexer add <name>`. `mazu --help`
has the rest.

## Use

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

Ask for "Arrival in 1080p". One form asks for what you did not say, such as audio and subtitles, and
the download starts. Watch it in Jellyfin, at the address that `mazu status` shows.

Services listen on loopback only, unless you install with `--lan` or `--tailscale`. Whoever can then
reach Jellyfin and knows the ID of a video can stream it without a login.

To work on mazu, read [AGENTS.md](AGENTS.md).

mazu is under the [MIT license](LICENSE).
