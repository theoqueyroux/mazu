<p align="center">
  <img src="assets/mazu-banner.svg" width="600" alt="Mazu, goddess of the sea">
</p>

# mazu

Ask Claude or Codex for a film, and it shows up in Jellyfin. mazu installs and connects Jellyfin,
Sonarr, Radarr, Prowlarr, Bazarr, qBittorrent and FlareSolverr on Linux and macOS. When nobody is
watching, they all sleep: on Linux, in about 6 MiB of memory.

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

### macOS

- A Mac with Apple silicon and macOS 14 or newer
- APFS or Mac OS Extended for the videos, as most disks of a Mac have
- [Docker Desktop](https://docs.docker.com/desktop/setup/install/mac-install/). Open it once and
  accept its terms.
- Recommended: [Tailscale](https://tailscale.com/download/mac)

With [Homebrew](https://brew.sh):

```sh
brew install --cask docker-desktop
brew install --cask tailscale-app # Recommended.
```

mazu runs while you are logged in. It keeps the Mac awake during playback, downloads and seeding,
unless you close the lid. To eject the disk of the videos, wait a few minutes after the last use, or
quit Docker.

## Install

Tell an AI agent on the machine that will hold the videos:

> Follow https://github.com/theoqueyroux/mazu/blob/master/docs/agent-install.md to install mazu.

Or do it yourself. This downloads the newest release and asks for the folder, your login and
whether to use Tailscale, if you have it:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh
```

Or build it, with Go or, on Linux, Nix: clone this repository and run `./install.sh`. Both take the
options of `mazu install`, such as `| sh -s -- --media /mnt/hdd/mazu`, which then asks nothing.

To upgrade mazu and its services, run `mazu update`. mazu 0.1.2 and older only update the services
with it: run the command above once more there, which keeps your login and choices.

If you type no password, mazu generates one. To change it, run `mazu install --login`.

mazu includes no indexer, so add one before the first download. First find its name, then add it:

```sh
mazu indexer search <text>
mazu indexer add <name>
```

mazu stops sharing a download once it is complete. Private indexers often require more: turn seeding
on with `mazu seed on`. `mazu --help` has the rest.

## Use

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

To work on mazu, read [AGENTS.md](AGENTS.md).

mazu is under the [MIT license](LICENSE).
