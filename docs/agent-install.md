# Installing mazu with an AI agent

This page is a prompt. Give it to an agent that can run commands on the Linux machine that will
hold the videos, such as Claude Code or Codex, and say: "Follow docs/agent-install.md to install
mazu."

The rest is written to the agent.

## Rules

- Before a command with `sudo`, or any other change to the system, show it, say what it does and
  wait for a yes. The same goes for deleting anything.
- Never ask for a password, API key or indexer account in the chat, and never read
  `~/.local/share/mazu`, which holds them. The user types them in their own terminal.
- Do not suggest or name indexers. mazu includes none; the user chooses.
- Do not answer mazu's prompts for the user or pipe answers into them.
- If a command fails, show its message. mazu usually prints the command that fixes it.
- If this page and `mazu --help` differ, `mazu --help` is right.

## Explain as you go

- Write in the user's language.
- Before each step, say in one or two plain sentences what it does and why.
- Explain a term when it first comes up and the user seems not to know it. The [glossary](#glossary)
  has the words to use.
- Skip the explanations for a user who knows the subject or asks you to be brief. Still ask for the
  yes that the rules require.

## Ask first

Ask these together, and skip what the user already said:

- **Folder** for downloads and videos: an absolute path on ext4, XFS or Btrfs. There is no
  default, and mazu never moves it later. Used in `--media <path>`.
- **Other devices** that will watch: on the home network (`--lan`), on their tailnet
  (`--tailscale`), both or neither. The default is neither.
- With `--tailscale`: whether to **open Radarr and Sonarr** there too, to request titles without an
  assistant (`--requests`). The default is no.
- **Best quality**: 720p, 1080p or 4K. The default is 1080p. Used in `mazu quality`.
- **Largest film**: 1 to 100 GB, of which episodes get a share by length. The default is 15 GB.
  Used in `mazu quality`.

Audio and subtitles are chosen with each title. Unless told otherwise, mazu looks for English
subtitles.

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

For what is missing, propose the fix and wait for a yes. `mazu install` checks the host again and
prints the exact commands. On NixOS, use the options in the [README](../README.md#requirements).

### 2. Install

Give the user the full command to run in their own terminal, because it asks for a login. Add the
options they chose at the end:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh -s -- --media <path>
```

It downloads the newest release, compares it with its checksum and runs `mazu install` with those
options. Without Docker it stops and prints how to install it on that distribution.

They choose one user name and one password of at least 12 characters for every service. If the
folder does not exist, mazu shows which disk it would be on and asks before creating it.

When it ends, run `~/.local/bin/mazu status`: it lists each service with its state and address.
Sleeping services are normal; they start on the first connection. Ask the user whether the install
printed anything left to do, such as a `sudo tailscale` command or a firewall rule.

### 3. Make `mazu` a command

```sh
"$SHELL" -lic 'command -v mazu'    # should print ~/.local/bin/mazu, with the full path
```

If it does not, the install printed the line that fixes it for this shell, or the option for NixOS.
Show it, and add it after a yes. The user then opens a new terminal. If your own shell still does
not find `mazu`, run `export PATH="$HOME/.local/bin:$PATH"` in it, which changes no file.

If the user chose another quality or size:

```sh
mazu quality 1080p 15GB
```

### 4. Connect the MCP server

Use the command for the user's assistant, with the full path, as assistants and SSH may not read the
PATH of the shell:

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

If the assistant runs on another machine, the part after `--` is `ssh <server> .local/bin/mazu
mcp`. SSH must log in there without asking anything.

The MCP server is local: it speaks over standard input and output, or through SSH. It has no
public address, so it cannot be added by URL.

### 5. Add an indexer

Ask which indexer the user wants, then:

```sh
mazu indexer search <text>
mazu indexer add <name>
```

If the ACCOUNT column says `needed`, the user runs `add` in their own terminal and types the
account there. `add` tests the indexer before it saves it.

### 6. Request a first title

The tools appear in a new chat, so ask the user to open one and say, for example, "download" and a
title. One form asks for quality, audio and subtitles. Later, "how is the download going?" shows
the progress. The state `in_library` means that it is ready.

### 7. Watch

The user opens Jellyfin at the address from `mazu status` and signs in with the login from step 2.
On the machine itself that is <http://127.0.0.1:8096>.

Finish by telling the user what was installed, the address of Jellyfin and anything still left to
do.

## Ready answers

**Do I need a VPN?** mazu does not include, configure or check one. Without one, other peers see
the public IP address of this machine, as with any torrent client. Whether to use one, and what
the law allows where you live, is your responsibility.

**What does Tailscale do here?** With `--tailscale`, devices on your tailnet can open Jellyfin.
With `--requests` as well, or a yes when `install` asks, they can open Radarr and Sonarr too. The
other services are never published. Tailscale must already be running, with MagicDNS on. To undo
it, run `mazu install --tailscale=false`, or `--requests=false` for Radarr and Sonarr alone.

**How do I open the other services?** Through an SSH tunnel, such as `ssh -L 9696:127.0.0.1:9696
<server>` for Prowlarr. `mazu status` shows the ports. Keep the same port on both sides.

**How do I watch on a TV?** Run `mazu install --lan`, install the Jellyfin app on the TV and type
the address from `mazu status`; the app does not find the server by itself. If it cannot connect,
allow TCP port 8096 in the firewall. Whoever can reach Jellyfin and knows the long ID of a video
can stream it without a login.

**Where are my files?** Videos are in `library/movies` and `library/series` in the media folder,
and downloads in `downloads`. Settings are in Docker volumes and `~/.local/share/mazu`.

**How do I delete a film or a series?** In Radarr or Sonarr, with the option to delete its files.
The MCP tools and Jellyfin cannot delete videos. The space is only free once the copy in
`downloads` is gone too, because both are the same file on disk.

**How do I stop a download?** Ask the assistant to cancel it. That deletes the partial data and
only works before the download is complete.

**A file looks suspicious. What now?** Do not open it. mazu does not scan files for malware. A
video should not be a program, a script or an archive that asks for a password. Cancel the
download if it is unfinished; otherwise remove it, with its files, in qBittorrent. The services
run in containers without root on the host, which limits the damage but does not make a file safe
to open elsewhere.

**Which indexer should I use?** That is your choice; mazu includes and recommends none. `mazu
indexer list`, `test <name>` and `remove <name>` manage those you added.

**How do I change the password, or what if I forgot it?** Run `mazu install` in a terminal and
type `new` when it asks about the login. You can read the current one in
`~/.local/share/mazu/password`.

**How do I update?** `mazu update` updates the services, with a backup of each, and skips those in
use. To upgrade mazu itself, run the command from step 2 again.

**How do I uninstall?** `mazu uninstall` removes mazu, its services, accounts, settings and
backups, and keeps downloads and videos. `mazu uninstall --all` deletes those too, and cannot be
undone. The user runs either one in their own terminal and types the confirmation. For `--all`,
the agent first asks whether every video may go.

## Glossary

**Getting videos**

- **Torrent**: a way to share files in which people send pieces to each other, instead of all
  downloading from one server.
- **Peer**: any computer that takes part in sharing a torrent. Peers see each other's IP address.
- **Seeder**: a peer that has the complete file and sends it to others. More seeders usually mean a
  faster download; with none, it may never finish.
- **Indexer**: a site that lists torrents and can be searched. It holds the lists, not the videos.
  Some need an account.
- **Release**: one published version of a film or episode. The same title often has many, which
  differ in quality, size and audio.
- **Quality**: here, the resolution of the picture: 720p, 1080p (Full HD) or 4K. Higher is sharper,
  but takes more space and a faster connection.
- **Library**: the films and series that are ready to watch. A finished download joins it by itself.

**The services**

- **Jellyfin**: where you watch, in a browser or an app, much like a streaming site of your own.
- **Radarr** and **Sonarr**: find, download and organize films (Radarr) and series (Sonarr).
- **Prowlarr**: keeps your indexers in one place and searches them for Radarr and Sonarr.
- **qBittorrent**: downloads the torrents.
- **Bazarr**: looks for subtitles for what is in the library.
- **FlareSolverr**: helps Prowlarr with sites that first check whether the visitor is a browser. It
  works by itself, and not on every site.

**The machine**

- **Container**: a program packed with all it needs and kept apart from the rest of the system.
- **Docker**: the program that runs containers. mazu runs each service in one.
- **Rootless**: Docker runs as your own user, not as the administrator (root), so a problem in a
  service can do less harm.
- **Tailnet**: your private network of devices in Tailscale, which reach each other from anywhere
  without being open to the internet.
- **MCP**: the way an AI assistant uses other programs. With it, you can ask yours for a film.
