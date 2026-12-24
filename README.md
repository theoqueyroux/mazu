<p align="center">
  <img src="assets/mazu-banner.svg" width="600" alt="Mazu, goddess of the sea">
</p>

# mazu

Ask Claude or Codex for a film, and it shows up in Jellyfin. mazu installs and connects Jellyfin,
Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on Linux. When nobody is watching, it
all sleeps in about 6 MiB of memory.

## Requirements

The recommended setup has both Docker and Tailscale. Docker is required; Tailscale is optional, and
lets you watch away from home.

### Linux

- systemd, on x86-64 or ARM64. Only x86-64 NixOS has been tested so far.
- ext4, XFS or Btrfs for the videos
- [Rootless Docker](https://docs.docker.com/engine/security/rootless/) with the Compose plugin
- Recommended: [Tailscale](https://tailscale.com/download/linux)

On NixOS:

```nix
virtualisation.docker.rootless.enable = true;
users.users.<you>.linger = true;
services.tailscale.enable = true; # Recommended.
```

## Install

Tell an AI agent on the server:

> Follow https://github.com/theoqueyroux/mazu/blob/master/docs/agent-install.md to install mazu.

Or do it yourself. This downloads the newest release and asks for the folder, your login and
whether to use Tailscale, if you have it. Run it again to upgrade:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh
```

Or build it, with Nix or Go: clone this repository and run `./install.sh`. Both take the options of
`mazu install`, such as `| sh -s -- --media /mnt/hdd/mazu`, which then asks nothing.

If you type no password, mazu generates one. To change it, run `mazu install --login`.

Before the first download, add an indexer, as mazu includes none: `mazu indexer search <text>` and
`mazu indexer add <name>`. `mazu --help` has the rest.

## Use

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

To work on mazu, read [AGENTS.md](AGENTS.md).

mazu is under the [MIT license](LICENSE).
