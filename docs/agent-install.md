# Installing pira with an AI agent

This page is a prompt. Give it to an agent that can run commands on the Linux machine that will
hold the videos, such as Claude Code or Codex, and say: "Follow docs/agent-install.md to install
pira."

The rest is written to the agent.

## Rules

- Before a command with `sudo`, or any other change to the system, show it, say what it does and
  wait for a yes. The same goes for deleting anything.
- Never ask for a password, API key or indexer account in the chat, and never read
  `~/.local/share/pira`, which holds them. The user types them in their own terminal.
- Do not suggest or name indexers. pira includes none; the user chooses.
- Do not answer pira's prompts for the user or pipe answers into them.
- If a command fails, show its message. pira usually prints the command that fixes it.
- If this page and `pira --help` differ, `pira --help` is right.

## Ask first

Ask these together, and skip what the user already said:

- **Folder** for downloads and videos: an absolute path on ext4, XFS or Btrfs. There is no
  default, and pira never moves it later. Used in `--media <path>`.
- **Other devices** that will watch: on the home network (`--lan`), on their tailnet
  (`--tailscale`), both or neither. The default is neither.
- With `--tailscale`: whether to **open Radarr and Sonarr** there too, to request titles without an
  assistant (`--requests`). The default is no.
- **Best quality**: 720p, 1080p or 4K. The default is 1080p. Used in `pira quality`.
- **Largest film**: 1 to 100 GB, of which episodes get a share by length. The default is 15 GB.
  Used in `pira quality`.

Audio and subtitles are chosen with each title. Unless told otherwise, pira looks for English
subtitles.

## Steps

### 1. Check the requirements

These commands change nothing:

```sh
docker compose version
systemctl --user cat docker.service      # rootless Docker
ls /var/lib/systemd/linger               # should list the user
grep "^$USER:" /etc/subuid /etc/subgid   # at least 65536 IDs in each
go version || nix --version              # Go 1.21 or newer, or Nix
df -hT <media folder or its parent>      # filesystem and free space
```

For what is missing, propose the fix and wait for a yes. `pira install` checks the host again and
prints the exact commands. On NixOS, use the options in the [README](../README.md#requirements).

### 2. Build

There are no binaries to download.

```sh
git clone https://github.com/theoqueyroux/pira
cd pira
CGO_ENABLED=0 go build    # with Go: gives ./pira
nix build                 # or with Nix: gives ./result/bin/pira
```

### 3. Install

Give the user the full command to run in their own terminal, because it asks for a login:

```sh
./pira install --media <path>    # add the options they chose; with Nix, ./result/bin/pira
```

They choose one user name and one password of at least 12 characters for every service. If the
folder does not exist, pira shows which disk it would be on and asks before creating it.

When it ends, run `~/.local/bin/pira status`: it lists each service with its state and address.
Sleeping services are normal; they start on the first connection. Ask the user whether the install
printed anything left to do, such as a `sudo tailscale` command or a firewall rule.

If the user chose another quality or size:

```sh
~/.local/bin/pira quality 1080p 15GB
```

### 4. Connect the MCP server

Use the command for the user's assistant:

```sh
claude mcp add --scope user pira -- ~/.local/bin/pira mcp
codex mcp add pira -- ~/.local/bin/pira mcp
```

If the assistant runs on another machine, the part after `--` is `ssh <server> .local/bin/pira
mcp`. SSH must log in there without asking anything.

The MCP server is local: it speaks over standard input and output, or through SSH. It has no
public address, so it cannot be added by URL.

### 5. Add an indexer

Ask which indexer the user wants, then:

```sh
~/.local/bin/pira indexer search <text>
~/.local/bin/pira indexer add <name>
```

If the ACCOUNT column says `needed`, the user runs `add` in their own terminal and types the
account there. `add` tests the indexer before it saves it.

### 6. Request a first title

The tools appear in a new chat, so ask the user to open one and say, for example, "download" and a
title. One form asks for quality, audio and subtitles. Later, "how is the download going?" shows
the progress. The state `in_library` means that it is ready.

### 7. Watch

The user opens Jellyfin at the address from `pira status` and signs in with the login from step 3.
On the machine itself that is <http://127.0.0.1:8096>.

Finish by telling the user what was installed, the address of Jellyfin and anything still left to
do.

## Ready answers

**Do I need a VPN?** pira does not include, configure or check one. Without one, other peers see
the public IP address of this machine, as with any torrent client. Whether to use one, and what
the law allows where you live, is your responsibility.

**What does Tailscale do here?** With `--tailscale`, devices on your tailnet can open Jellyfin.
With `--requests` as well, or a yes when `install` asks, they can open Radarr and Sonarr too. The
other services are never published. Tailscale must already be running, with MagicDNS on. To undo
it, run `pira install --tailscale=false`, or `--requests=false` for Radarr and Sonarr alone.

**How do I open the other services?** Through an SSH tunnel, such as `ssh -L 9696:127.0.0.1:9696
<server>` for Prowlarr. `pira status` shows the ports. Keep the same port on both sides.

**How do I watch on a TV?** Run `pira install --lan`, install the Jellyfin app on the TV and type
the address from `pira status`; the app does not find the server by itself. If it cannot connect,
allow TCP port 8096 in the firewall. Whoever can reach Jellyfin and knows the long ID of a video
can stream it without a login.

**Where are my files?** Videos are in `library/movies` and `library/series` in the media folder,
and downloads in `downloads`. Settings are in Docker volumes and `~/.local/share/pira`.

**How do I delete a film or a series?** In Radarr or Sonarr, with the option to delete its files.
The MCP tools and Jellyfin cannot delete videos. The space is only free once the copy in
`downloads` is gone too, because both are the same file on disk.

**How do I stop a download?** Ask the assistant to cancel it. That deletes the partial data and
only works before the download is complete.

**A file looks suspicious. What now?** Do not open it. pira does not scan files for malware. A
video should not be a program, a script or an archive that asks for a password. Cancel the
download if it is unfinished; otherwise remove it, with its files, in qBittorrent. The services
run in containers without root on the host, which limits the damage but does not make a file safe
to open elsewhere.

**Which indexer should I use?** That is your choice; pira includes and recommends none. `pira
indexer list`, `test <name>` and `remove <name>` manage those you added.

**How do I change the password, or what if I forgot it?** Run `pira install` in a terminal and
type `new` when it asks about the login. You can read the current one in
`~/.local/share/pira/password`.

**How do I update?** `pira update` updates the services, with a backup of each, and skips those in
use. To upgrade pira itself, run `git pull` in the clone, build and run `./pira install` again.

**How do I uninstall?** `pira uninstall` removes pira, its services, accounts, settings and
backups, and keeps downloads and videos. `pira uninstall --all` deletes those too, and cannot be
undone. The user runs either one in their own terminal and types the confirmation. For `--all`,
the agent first asks whether every video may go.
