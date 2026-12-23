# Working on mazu

Notes for coding agents and contributors. To install mazu for a user, follow
[docs/agent-install.md](docs/agent-install.md) instead.

mazu is a Go command line tool and MCP server for Linux. It installs Jellyfin, Sonarr, Radarr,
Prowlarr, Bazarr, qBittorrent and FlareSolverr in rootless Docker under systemd user units, starts
each when something connects to it and stops it when it is idle.

Read [docs/decisions.md](docs/decisions.md) before you change behavior: it has the reason for most
choices. Update it when a decision changes, and the README when commands or options do.

## Build and check

```sh
CGO_ENABLED=0 go build                     # gives ./mazu
nix build                                  # gives ./result/bin/mazu
nix develop -c scripts/check.sh            # every check a commit must pass
nix develop -c go test ./internal/mcp      # one package
git config core.hooksPath scripts/hooks    # run the checks before each commit
```

`check.sh` runs gofmt, nixfmt, shellcheck, go vet, staticcheck and the tests with the race detector,
and limits lines to 100 characters. Nix only sees files that git tracks, so `git add` new ones
before you build. A change of Go dependencies also needs a new `vendorHash` in `nix/package.nix`.

## Test in a VM

Never test `install`, `update`, `down` or `uninstall` on the machine you work on: they change its
services, and `uninstall --all` deletes videos. Use the disposable VM, which needs Nix and KVM:

```sh
export MAZU_VM_DIR=~/.cache/mazu-vm-mine MAZU_VM_PORT=2230
scripts/vm.sh up
scripts/vm.sh copy result/bin/mazu mazu
scripts/vm.sh ssh './mazu install --media /mnt/media/mazu'
scripts/vm.sh down                         # then delete $MAZU_VM_DIR
```

- `MAZU_VM_NAME=vm-tailnet` starts a VM with a tailnet of its own.
- Also try installs under `umask 0007`: files that containers read need their mode set explicitly.
- `scripts/e2e.sh` runs every end-to-end test in a new VM and takes about 8 minutes. Run it only
  when asked.
- There are few unit tests on purpose. Add one for a real bug, not for coverage.

## Layout

| Path | Content |
| --- | --- |
| `internal/cli` | arguments and usage text |
| `internal/manage` | every operation: install, update, uninstall, access, hold, run, indexer |
| `internal/mcp` | the MCP server |
| `internal/stack` | the services; `files/` has the Compose file, images and unit templates |
| `internal/systemd`, `docker`, `host` | the machine: units, the rootless daemon, requirements |
| `internal/servarr` | Sonarr, Radarr and Prowlarr |
| `internal/jellyfin`, `qbittorrent`, `bazarr` | the other services |
| `internal/api`, `activity` | HTTP client; busy or idle |
| `internal/media` | disk checks, the marker file, erasing |
| `internal/config`, `files` | saved choices and secrets; atomic writes |
| `internal/solver` | the relay that wakes FlareSolverr |
| `internal/tailscale` | serve rules |
| `internal/image` | image registries |
| `nix/`, `scripts/`, `test/` | package and VMs; checks; end-to-end tests and their fake indexer |

## Rules

**Media**
- Never use sudo, chown, reformat or move the user's media. Only `uninstall --all` deletes it.
- The `.mazu` marker holds the ID of the disk. If it is missing or different, refuse; only `install`
  restores one, after the checks in `internal/media`.
- Imports are hardlinks, so downloads and library stay on one filesystem and in one mount.
  qBittorrent never sees the library.

**Docker and systemd**
- Use only the user's rootless daemon, addressed explicitly, never the shell's Docker context.
- The named volumes hold the settings of the services. Never remove them outside `uninstall`.
- Touch only units, containers and rules that mazu made.
- A service lives while its proxy, hold or check unit needs it (`StopWhenUnneeded`). FlareSolverr
  only wakes through its socket.
- Unknown activity counts as busy. `install` and `update` leave busy services alone.
- Commands that change the installation take `lockOperation`; whatever starts or replaces one
  container takes `lockService`.

**Secrets and untrusted text**
- `config.json`, `password` and `secrets/*.env` have mode 0600. No secret goes into git, the Compose
  file, logs, the Nix store or MCP output.
- Release names and other text from indexers are untrusted. MCP returns them only in fields that
  start with `untrusted_`.

**Network**
- Services listen on loopback unless the user chooses `--lan` or `--tailscale`.
- For Tailscale use `serve`, never Funnel. Remove only rules that are recorded as mazu's and still
  look as mazu made them. Where only root may change them, print the command and do not fail.
- `--tailscale` publishes only Jellyfin; `--requests` adds Radarr and Sonarr.

**MCP**
- At most one form per title, never a list of releases, and nothing that deletes media.
- Quality changes and new indexers need the user's yes. Accounts and passwords never pass through
  it.

**Scope**
- Never suggest or include an indexer, and add no VPN support.
- mazu is built from source: no binary releases.

## Commits

- Write code, docs and messages in English. The subject is a short imperative sentence.
- Sign every commit. If signing fails, leave the work uncommitted and say so.
- No co-author lines and no mention of AI tools as authors, in commits or files.
- Do not push, tag, release or rewrite history unless the maintainer asks.
