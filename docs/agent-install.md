# Installing mazu with an AI agent

Give this page to an agent that can run commands on the Linux machine that will hold the videos,
such as Claude Code or Codex, and say: "Follow docs/agent-install.md to install mazu." The rest is
written to the agent.

## Rules

- Before a command with `sudo`, any other change to the system or deleting anything, show it, say
  what it does and wait for a yes.
- Never ask for a password, API key or indexer account in the chat, and never read
  `~/.local/share/mazu`, which holds them. The user types them in their own terminal.
- Do not suggest or name indexers. mazu includes none; the user chooses.
- Do not answer mazu's prompts for the user or pipe answers into them.
- If a command fails, show its message, which usually has the command that fixes it.
- If this page and `mazu --help` differ, `mazu --help` is right.
- Write in the user's language. Before each step, say in one or two plain sentences what it does and
  why, and explain a [term](#glossary) when it first comes up. Leave the explanations out for a user
  who knows the subject.

## Ask first

Ask these together, and skip what the user already said:

- **Folder** for downloads and videos: an absolute path on ext4, XFS or Btrfs. There is no
  default, and mazu never moves it later (`--media <path>`).
  A disk mounted by hand also needs a line in `/etc/fstab`.
- **Other devices** that will watch: on the home network (`--lan`), on their tailnet
  (`--tailscale`), both or, by default, neither.
- With `--tailscale`: whether to open Radarr and Sonarr there too, to request titles without an
  assistant (`--requests`). The default is no.
- **Best quality** (720p, 1080p or 4K) and **largest film** (1 to 100 GB; episodes get a share by
  length). The default is 1080p and 15 GB.

## Steps

### 1. Check the requirements

These commands change nothing:

```sh
docker compose version
systemctl --user cat docker.service      # rootless Docker
ls /var/lib/systemd/linger               # should list the user
grep "^$USER:" /etc/subuid /etc/subgid   # at least 65536 IDs in each
uname -m                                 # x86_64 or aarch64
df -hT <media folder or its parent>      # filesystem and free space
```

Propose a fix for what is missing; `mazu install` checks again and prints the exact commands. On
NixOS, use the options in the [README](../README.md#requirements). If other people have accounts on
this machine, warn that one could take a sleeping service's port and get the password mazu sends.

### 2. Install

Give the user this command, with the options they chose at the end, to run in their own terminal:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh -s -- --media <path>
```

It downloads the newest release, compares it with its checksum and runs `mazu install`, which asks
for one user name and one password, of at least 12 characters, for every service.

Then run `~/.local/bin/mazu status`, which lists each service with its address. Sleeping is normal:
services start on the first connection. Ask whether the install printed anything left to do, such as
a `sudo tailscale` command or a firewall rule.

### 3. Make `mazu` a command

```sh
"$SHELL" -lic 'command -v mazu'    # should print ~/.local/bin/mazu, with the full path
```

If it does not, the install printed the line that fixes it for this shell, or the option for NixOS.
Add it after a yes; the user then opens a new terminal. In your own shell, run
`export PATH="$HOME/.local/bin:$PATH"` if needed.

If the user chose another quality or size, run, for example, `mazu quality 4K 30GB`.

### 4. Connect the MCP server

Use the command for the user's assistant, with the full path:

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

From another machine, the part after `--` is `ssh <server> .local/bin/mazu mcp`, and SSH must log in
without asking anything. There is no public address, so it cannot be added by URL.

### 5. Add an indexer

Ask which indexer the user wants, then:

```sh
mazu indexer search <text>
mazu indexer add <name>    # tests it first
```

If the ACCOUNT column says `needed`, the user runs `add` in their own terminal and types the
account there.

### 6. Request a title and watch

The tools appear in a new chat. Ask the user to open one and say, for example, "download" and a
title. One form asks for quality, audio and subtitles; "how is the download going?" shows the
progress. When it is in the library, they open Jellyfin at the address from `mazu status` and sign
in with the login from step 2.

Finish by saying what was installed, the address of Jellyfin and anything still left to do.

## Ready answers

**Do I need a VPN?** mazu does not include, configure or check one. Without one, other peers see
the public IP address of this machine, as with any torrent client. Whether to use one, and what
the law allows where you live, is your responsibility.

**What does Tailscale do here?** It lets devices on your tailnet open Jellyfin and, with
`--requests`, Radarr and Sonarr. It must already be running, with MagicDNS on. To undo it, run
`mazu install --tailscale=false`, or `--requests=false` for Radarr and Sonarr alone.

**How do I open the other services?** Through an SSH tunnel, such as `ssh -L 9696:127.0.0.1:9696
<server>` for Prowlarr. `mazu status` shows the ports. Keep the same port on both sides.

**How do I watch on a TV?** Run `mazu install --lan` and type the address from `mazu status` in the
Jellyfin app of the TV. If it cannot connect, allow TCP port 8096 in the firewall. Whoever can reach
Jellyfin and knows the long ID of a video can stream it without a login.

**Where are my files?** Videos are in `library` and downloads in `downloads`, in the media folder.
Settings are in Docker volumes and `~/.local/share/mazu`.

**How do I delete a film or a series?** In Radarr or Sonarr, with the option to delete its files.
The assistant cannot. The space is only free once the copy in `downloads` is gone too, because both
are the same file on disk.

**How do I stop a download?** Ask the assistant to cancel it; that deletes the partial data.

**A file looks suspicious. What now?** Do not open it; mazu does not scan for malware. Cancel the
download or, if it is complete, remove it with its files in qBittorrent.

**How do I manage indexers?** With `mazu indexer list`, `test <name>` and `remove <name>`.

**How do I change the password, or what if I forgot it?** Run `mazu install` in a terminal and
type `new` when it asks about the login. The current one is in `~/.local/share/mazu/password`.

**How do I update?** `mazu update` updates the services and skips those in use. To upgrade mazu
itself, run the command from step 2 again.

**How do I uninstall?** `mazu uninstall` keeps your videos and downloads. `--all` deletes them for
good: first ask if every video may go. The user runs it in their own terminal and confirms there.
Like `mazu down`, it stops everything at once, even while somebody is watching.

## Glossary

- **Torrent**: a way to share files in which people send each other pieces of them.
- **Peer**: a computer that takes part in sharing a torrent.
- **Seeder**: a peer that has the complete file; more of them usually mean a faster download.
- **Indexer**: a site that lists torrents and can be searched; it does not hold the videos.
- **Release**: one published version of a title, with its own quality, size and audio.
- **Quality**: the resolution, from 720p to 4K; higher is sharper and takes more space.
- **Library**: the films and series that are ready to watch.
- **Jellyfin**: where you watch, like a streaming site of your own.
- **Radarr** and **Sonarr**: find and organize films (Radarr) and series (Sonarr).
- **Prowlarr**: searches your indexers for them; **FlareSolverr** helps with sites that block it.
- **qBittorrent** downloads the torrents, and **Bazarr** looks for subtitles.
- **Docker**: runs each service in a container, apart from the system; **rootless** means without
  administrator rights.
- **Tailnet**: your private network of devices in Tailscale.
- **MCP**: how an AI assistant uses other programs, such as mazu.
