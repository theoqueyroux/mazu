#!/usr/bin/env bash
# Prints the memory of a user's systemd manager and rootless Docker without page cache.
# Usage: idle-memory.sh <uid>
set -euo pipefail

manager=/sys/fs/cgroup/user.slice/user-$1.slice/user@$1.service

# Everything charged to the cgroup except file pages, which the kernel can drop.
used_mib() {
  awk -v total="$(< "$1/memory.current")" '
    $1 == "file" || $1 == "slab_reclaimable" { total -= $2 }
    END { printf "%.1f", total / 1048576 }
  ' "$1/memory.stat"
}

printf 'user manager and everything it runs: %s MiB\n' "$(used_mib "$manager")"
docker=$manager/app.slice/docker.service
if [[ -d $docker ]]; then
  printf 'of which the Docker daemon: %s MiB\n' "$(used_mib "$docker")"
else
  echo 'the Docker daemon is stopped'
fi
