#!/usr/bin/env bash
# Runs the end-to-end tests in a new disposable VM and exits with an error if one fails.
# E2E_KEEP_VM=1 leaves the VM running afterwards.
set -euo pipefail

product=mazu
root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
export MAZU_VM_DIR=${MAZU_VM_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/mazu-vm-e2e}
export MAZU_VM_PORT=${MAZU_VM_PORT:-2227}
current='start the VM'

vm() { "$root/scripts/vm.sh" "$@"; }

guest() { vm ssh "PRODUCT=$product ./guest.sh $*"; }

fail() {
  printf 'e2e: %s\n' "$*" >&2
  exit 1
}

step() {
  local start=$SECONDS
  current=$1
  shift
  printf '\n=== %s\n' "$current"
  "$@"
  printf -- '--- ok: %s (%d s)\n' "$current" $((SECONDS - start))
}

finish() {
  local code=$?
  if ((code != 0)); then
    vm ssh journalctl --user --boot --no-pager > "$MAZU_VM_DIR/journal.log" 2>&1 || true
    printf '\nFAIL: %s; see %s\n' "$current" "$MAZU_VM_DIR/journal.log"
  else
    printf '\nPASS: all tests in %d s\n' "$SECONDS"
  fi
  [[ -n ${E2E_KEEP_VM:-} ]] || vm down || true
  exit "$code"
}

start_vm() {
  if vm ssh true 2> /dev/null; then vm down; fi
  vm reset
  vm up
  vm copy "$(nix build --no-link --print-out-paths "$root")/bin/$product" "$product"
  vm copy "$root/test/e2e/guest.sh" guest.sh
}

# The modification times also show a file that was written and deleted again.
mount_point() {
  ! vm root mountpoint --quiet /mnt/media || fail 'the media disk is still mounted'
  vm root "find /mnt/media -printf '%p %y %m %u %g %s %T@\n'"
}

expect_untouched() {
  diff <(printf '%s\n' "$1") <(mount_point) || fail 'something wrote to the empty mount point'
}

missing_disk() {
  local before
  vm root umount /mnt/media
  before=$(mount_point)
  guest services_without_media_are_off
  guest product up
  if guest product install; then fail 'install accepted an empty mount point'; fi
  guest services_without_media_are_off
  expect_untouched "$before"

  vm down
  # The disk comes back under another name, so the system cannot find the one it mounts.
  QEMU_OPTS='-set device.media.serial=renamed' vm up
  guest services_without_media_are_off
  guest product up
  if guest product install; then fail 'install accepted an empty mount point'; fi
  guest services_without_media_are_off
  expect_untouched "$before"

  vm root mount /dev/disk/by-id/virtio-renamed /mnt/media
  guest services_return
}

trap finish EXIT
step 'start a new VM' start_vm
step 'install' guest install
step 'login: change killed halfway, then another one' guest interrupt_login
step 'a: request, download, import and play a film' guest film
step 'b: everything stops when idle' guest wait_for_sleep
step 'b: a slow download keeps its services up' guest stay_awake
step 'b: everything stops after the import' guest wait_for_sleep
step 'c: a failed update brings the settings back' guest failed_update
step 'd: missing media disk' missing_disk
step 'e: uninstall keeps the media' guest uninstall
step 'e: uninstall --all deletes the videos and nothing else' guest uninstall_all
