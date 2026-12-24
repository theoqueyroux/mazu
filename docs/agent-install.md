# Installing mazu with an AI agent

Give this page to an agent that can run commands on the Linux machine that will hold the videos,
such as Claude Code or Codex, and say: "Follow docs/agent-install.md to install mazu." The rest is
written to the agent.

Check the machine, ask everything once, then install without asking again at each step.

## Rules

- Be short and professional, in the user's language. Judge how technical they are from how they
  write and what the machine has; never ask. An expert gets only the questions and the result, a
  newcomer also one plain sentence for each choice. Explain more only if asked: see the
  [glossary](#glossary).
- Before `sudo`, a change to the system that they have not agreed to yet or deleting anything, show
  the command and wait for a yes.
- Never ask for a password, API key or indexer account in the chat, and never read
  `~/.local/share/mazu`, which holds them. The user types and reads them in their own terminal.
- Do not suggest or name indexers. mazu includes none; the user chooses.
- If a command fails, show its message, which usually has the command that fixes it.
- If this page and `mazu --help` differ, `mazu --help` is right.

## 1. Check, without a report

```sh
docker compose version
systemctl --user cat docker.service      # rootless Docker
ls /var/lib/systemd/linger               # should list the user
grep "^$USER:" /etc/subuid /etc/subgid   # at least 65536 IDs in each
uname -m                                 # x86_64 or aarch64
df -hT -x tmpfs -x devtmpfs              # disks: ext4, XFS or Btrfs
tailscale status --peers=false           # is there a tailnet?
"$SHELL" -lic 'echo $PATH'               # is ~/.local/bin in it?
```

Tell the user only what blocks the install, with the commands that fix it. On NixOS, use the options
in the [README](../README.md#requirements).

## 2. Ask once

Ask all of this in one message, with the defaults filled in, so that "ok" is a full answer:

- **Folder** for downloads and videos. Propose one on the disk with the most space, and name the
  disk. mazu never moves it later. A disk mounted by hand also needs a line in `/etc/fstab`.
- **Other devices** that will watch: on the home network (`--lan`) or, if there is one, on their
  tailnet (`--tailscale`). Default: neither.
- With a tailnet: open Radarr and Sonarr there too, to request titles without an assistant
  (`--requests`)? Default: no.
- **Best quality** (720p, 1080p or 4K) and **largest film** (1 to 100 GB). Default: 1080p, 15 GB.
- **Password** for every service: mazu generates one, which they read in a file, or they run the
  install themselves and type their own. Default: generated.
- **Indexers** to add, if they know which. Default: later.
- May you connect mazu to their assistant and, if needed, add `~/.local/bin` to the PATH of their
  shell? Default: yes.

If other people have accounts on this machine, warn that one could take a sleeping service's port
and get the password mazu sends.

## 3. Install

Create the folder with `mkdir -p` if it is missing, and run this with the options they chose at the
end. It can take several minutes. `setsid` keeps it from waiting for answers in a terminal:

```sh
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | setsid -w sh -s -- --media <path>
```

In a clone of mazu, `setsid -w ./install.sh --media <path> < /dev/null` builds that clone instead.
For a password of their own, give the user the command without `setsid -w` to run themselves.

Then do the rest of what they agreed to:

```sh
~/.local/bin/mazu quality 1080p 15GB                        # if not the default
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp   # for Claude Code
codex mcp add mazu -- ~/.local/bin/mazu mcp                 # for Codex
~/.local/bin/mazu indexer search <text>                     # finds the name to add
~/.local/bin/mazu indexer add <name>                        # tests it first
~/.local/bin/mazu status                                    # addresses
```

- For the PATH, use the line that the install printed, or its option for NixOS.
- If the assistant runs on another machine, the part after `--` is `ssh <server> .local/bin/mazu
  mcp`, and SSH must log in without asking anything. It cannot be added by URL.
- If the ACCOUNT column of an indexer says `needed`, the user runs `add` in their own terminal.

## 4. Finish

Say in a few lines:

- the address of Jellyfin and the user name, which is `mazu` with a generated password. To read that
  password: `cat ~/.local/share/mazu/password`, in their own terminal;
- what the install left to do, such as a `sudo tailscale` command or a firewall rule;
- how to go on: in a new chat, where the tools appear, ask to add an indexer, if there is none, or
  to download a title. When it is in the library, watch it in Jellyfin.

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

**A file looks suspicious. What now?** Do not open it; mazu does not scan for malware. Cancel the
download or, if it is complete, remove it with its files in qBittorrent.

**How do I change the password, or what if I forgot it?** Run `mazu install` in a terminal and
type `new` when it asks about the login. The current one is in `~/.local/share/mazu/password`.

**How do I update?** `mazu update` updates the services and skips those in use. To upgrade mazu
itself, run the command from step 3 again.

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
