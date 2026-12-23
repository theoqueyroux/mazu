# Performance

Measured in the test VM (`nix/vm.nix`: 8 cores and 4 GiB on an NVMe host, NixOS 27.05,
Docker 29.10.1, overlayfs snapshotter, slirp4netns with the builtin port driver).
Memory excludes page cache and reclaimable slab: `scripts/idle-memory.sh <uid>`.

## Idle memory

| State | User manager and children | Docker daemon |
| --- | --- | --- |
| Asleep, daemon stopped | 5.2 to 5.9 MiB | 0 |
| Asleep, daemon left running | 67 to 70 MiB | 64 to 65 MiB |

## Wake-up, first byte of a request to Prowlarr

| Start | Time |
| --- | --- |
| Daemon stopped | 2.6 to 3.6 s (8 runs) |
| Daemon stopped, first use after boot | 2.5 s |

## CLI

| Command | Time |
| --- | --- |
| `projpira status` | 21 ms |
| `projpira install`, images present, daemon stopped | 1.5 s |
