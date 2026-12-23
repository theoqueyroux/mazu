# Performance

Measured in the test VM (`nix/vm.nix`: 8 cores and 4 GiB on an NVMe host, NixOS 27.05,
Docker 29.10.1, overlayfs snapshotter, slirp4netns with the builtin port driver).
Memory excludes page cache and reclaimable slab: `scripts/idle-memory.sh <uid>`.

## Idle memory

| State | User manager and children | Docker daemon |
| --- | --- | --- |
| Asleep, daemon stopped | 5.2 to 5.9 MiB | 0 |
| Asleep, daemon left running | 67 to 70 MiB | 64 to 65 MiB |

## Wake-up, first byte of a request

| Start | Time |
| --- | --- |
| Prowlarr, daemon stopped | 2.6 to 3.6 s (8 runs) |
| Prowlarr, daemon stopped, first use after boot | 2.5 s |
| Jellyfin | 2.8 s |

## CLI

| Command | Time |
| --- | --- |
| `mazu status` | 21 ms |
| `mazu install`, first time, downloads included | 64 s |
| `mazu install` again | 16 s |
| `mazu update`, all six services | 58 s |

`mazu mcp` uses 3 MB of private memory. The program is one file of 11.8 MB.

## From download to library

| Step | Time |
| --- | --- |
| Download complete to film in the library | 11 s |
| Services idle to English subtitle | 15 s |
