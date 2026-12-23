# pira

Installs Jellyfin, Sonarr, Radarr, Prowlarr, Bazarr and qBittorrent on a headless Linux server and
runs them as one thing. They start when you use them and stop when they are idle, together with
Docker. Asleep, everything takes about 6 MiB of memory.

pira connects the services to each other, so you never copy an API key. It includes no indexers:
you add your own.

## Requirements

- Linux with systemd, including `systemd-socket-proxyd`
- Docker with its Compose plugin, set up in
  [rootless mode](https://docs.docker.com/engine/security/rootless/)
- A disk with ext4, XFS or Btrfs for downloads and videos; the install can create the directory

If something is missing, `pira install` prints the command that fixes it. It never runs `sudo`.

On NixOS:

```nix
virtualisation.docker.rootless.enable = true;
users.users.<you>.linger = true;
```

## Install

```sh
nix build
./result/bin/pira install --media /mnt/media/pira
```

Without Nix, `CGO_ENABLED=0 go build` makes the same program. The install puts it in
`~/.local/bin`.

The install asks for one name and password for every service, and ends with their addresses. Then:

1. Find an indexer with `pira indexer search <text>` and add it with `pira indexer add <name>`.
2. Request a film in Radarr, <http://127.0.0.1:7878>, or a series in Sonarr,
   <http://127.0.0.1:8989>.
3. Watch it in Jellyfin, <http://127.0.0.1:8096>.

## Commands

| Command | What it does |
| --- | --- |
| `pira status` | shows each service, its state and its address |
| `pira up`, `pira down` | starts or stops listening; `down` stops every service at once |
| `pira update` | updates idle services; one that fails to start gets its old version back |
| `pira quality` | shows the best quality and size to pick; `pira quality 4K 40GB` sets them |
| `pira indexer` | searches, adds, lists, tests and removes the sites to look for releases |
| `pira mcp` | lets an AI assistant search, download and change the two above |
| `pira install` | repairs, or changes the name and password |
| `pira uninstall` | removes pira and all it made, except your downloads and videos |
| `pira uninstall --all` | removes those too |

## Access from other machines

Every service listens on loopback only. From elsewhere, use an SSH tunnel, or run the install again
with one of these:

- `--tailscale` publishes Jellyfin and Prowlarr on your tailnet, never on the Internet.
  It needs [Tailscale](https://tailscale.com/download/linux) installed and logged in. If only root
  may publish there, the install ends with the command to run.
- `--lan` opens Jellyfin to your local network.

Anyone who can reach Jellyfin and knows the long ID of a video can stream it without a login.

## MCP

`pira mcp` speaks over standard input and output, so a client runs it on the server, for example
with `ssh server .local/bin/pira mcp`. It can search, download, show progress and cancel, set
the quality, and add indexers that need no account. It cannot delete media.

Before a download it shows a form with the quality, audio language and subtitles, and Radarr or
Sonarr pick the release. It also asks before every change. A client that cannot show forms has to
pass the question on to you, and pira cannot check that it did.

## Known limits

- An imported film and its download are one file on disk. While qBittorrent shares it, a hijacked
  qBittorrent could change it.
- On a machine with other users, one of them could take the port of a sleeping service and receive
  the password that pira sends there.
- pira recognises an unmounted disk by its marker file. If you mount the disk by hand, add it to
  `/etc/fstab` so that systemd knows about it too.

## More

[Decisions](docs/decisions.md), [performance](docs/performance.md).

`nix develop -c scripts/check.sh` runs the checks and `scripts/e2e.sh` runs the end-to-end tests in
a virtual machine.
