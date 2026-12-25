# Installing mazu with an AI agent

You are the agent. The goal is a working mazu on the machine that will hold the videos,
connected to the user's assistant over MCP. Run the commands there, as the user's own account.

## Rules

- Never run `sudo` or install Docker. Show the user the exact command, wait until they have run it,
  then go on.
- Passwords, API keys and indexer accounts never go through the chat or a command line. Never open
  the files in `~/.local/share/mazu`, which hold them; the command in step 1 shows only the folder.
- mazu includes no indexer. Do not suggest or name one; the user chooses.
- Never ask again what the user already said. Ask nothing that step 2 does not list.
- If a command fails, its message usually has the fix. Pass on that fix, without any secret in it.

## 1. Look

```sh
sed -n 's/^  "Media": "\(.*\)",$/\1/p' ~/.local/share/mazu/config.json 2> /dev/null
df -hT -x tmpfs -x devtmpfs
```

If the first line prints a folder, mazu is installed and keeps its videos there. Then skip step 2
and run step 3 with that folder, which repairs or upgrades mazu and keeps every choice.

That machine has to run Linux, or macOS on Apple silicon. On macOS, look at the disks with `df -h`
instead. Do not check the other requirements, because the install does so before it changes
anything. On macOS it may stop because Docker or Homebrew is missing: show the user the commands
that it prints, complete.

## 2. Ask once

Send one short message with only what is still open:

- **Folder** for downloads and videos. Propose an absolute path on the ext4, XFS, Btrfs or
  (macOS) APFS disk with the most space, and name the disk. mazu never moves it later.
- **Indexer** to add. "Later" is an answer.

Also say in it that you will connect mazu to their assistant, and that mazu has no VPN and does not
check for one: other peers see this machine's public IP address, and using a VPN is up to them.
If other people have accounts on this machine, warn that one could take a sleeping service's port
and get the password mazu sends.

## 3. Install

First make sure that the disk is mounted, even if the user gave the path. Below `/mnt`, `/media`,
`/run/media` and `/Volumes`, `--media` refuses a missing or empty folder that is on no disk there;
elsewhere it creates a missing one without asking, on the system disk if the right one is absent.
Then run one of these yourself, with the real path. It asks nothing, generates the password and can
take several minutes, so allow for that. After an interruption, run it again.

```sh
# the newest release
curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh -s -- --media /mnt/hdd/mazu

# in a clone of mazu, which it builds
./install.sh --media /mnt/hdd/mazu
```

If you cannot run commands there, give the user that one line, complete.

Add an option only if the user asked for what it does. A later install without it keeps the choice,
and `=false` turns it off:

- `--lan` opens Jellyfin to the local network, such as for a TV.
- `--tailscale` publishes Jellyfin on their tailnet. Radarr and Sonarr stay closed there unless you
  add `--requests`.
- `--login` lets them type their own password, so only they can run it, in their own terminal:
  `~/.local/bin/mazu install --login`.

## 4. Connect

Run the line for the user's assistant, on the machine where the assistant runs:

```sh
claude mcp add --scope user mazu -- ~/.local/bin/mazu mcp
codex mcp add mazu -- ~/.local/bin/mazu mcp
```

If that is another machine, the part after `--` is `ssh <server> .local/bin/mazu mcp`, and SSH must
log in without asking anything. mazu has no URL to connect to.

If the user named an indexer, find its exact name and read the ACCESS column:

```sh
~/.local/bin/mazu indexer search <text>
~/.local/bin/mazu indexer add <name>
```

With `public`, run `add` yourself. With `private` or `semi-private`, the user runs it in their own
terminal, where it asks for the account.

If an indexer fails, give the cause and the command to try again. Once it works, say so and move on.

## 5. Finish

Show the facts that the install printed, as it printed them: one per line, in aligned columns.
Leave out what is done, such as `connect`. Keep every warning and every step it left to the user,
such as a `sudo tailscale` command or the line for the PATH, complete. Do not sum up your work.
The `password` line and `mazu install --login` are for the user's own terminal: show them, never run
them. Pass on what it says about Tailscale in one sentence, as recommended but optional, and do not
ask about it.

End with what comes next: open a new chat with the assistant and ask mazu for a film or series, or
for an indexer first if there is none. From then on the MCP server guides the assistant.

## If the user asks later

`~/.local/bin/mazu --help` lists every command. It does not say that:

- `mazu update` upgrades mazu and its services. mazu 0.1.2 and older only update the services with
  it: upgrade those once with steps 1 and 3.
- The other services open through an SSH tunnel with the same port on both sides, such as
  `ssh -L 9696:127.0.0.1:9696 <server>` for Prowlarr. `mazu status` shows the ports.
- `mazu delete <title>` deletes a film or series with its download, which is the same file on disk.
  The user runs it in their own terminal and confirms there.
- `mazu uninstall` and `mazu down` stop everything at once, even while somebody is watching.
  `uninstall --all` deletes every video for good. The user runs `uninstall` in their own terminal
  and confirms there.
