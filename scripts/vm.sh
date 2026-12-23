#!/usr/bin/env bash
# Runs the disposable test VM. Its disks live in $PROJPIRA_VM_DIR and SSH listens on the
# loopback port $PROJPIRA_VM_PORT, so several VMs can run side by side.
# PROJPIRA_VM_NAME=vm-tailnet starts the one with a tailnet of its own.
set -euo pipefail

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
state=${PROJPIRA_VM_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/projpira-vm}
port=${PROJPIRA_VM_PORT:-2222}
name=${PROJPIRA_VM_NAME:-vm}
ssh_options=(
  -F none -o "Port=$port"
  -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR
  -o PreferredAuthentications=none -o ConnectTimeout=2
)

vm_ssh() {
  local user=$1
  shift
  # shellcheck disable=SC2029 # Commands are written for the VM and expand here on purpose.
  ssh "${ssh_options[@]}" "$user@127.0.0.1" "$@"
}

vm_up() {
  local system
  system=$(nix build --no-link --print-out-paths \
    "$root#nixosConfigurations.$name.config.system.build.vm")
  mkdir -p "$state"
  QEMU_NET_OPTS="hostfwd=tcp:127.0.0.1:$port-:22" \
    NIX_DISK_IMAGE=$state/system.qcow2 TMPDIR=$state USE_TMPDIR=1 \
    setsid "$system/bin/run-projpira-vm-vm" &> "$state/console.log" < /dev/null &
  wait_for_ssh
}

wait_for_ssh() {
  local deadline=$((SECONDS + 120))
  until vm_ssh tester true 2> /dev/null; do
    ((SECONDS < deadline)) || { echo "vm: no SSH, see $state/console.log" >&2; exit 1; }
    sleep 0.2
  done
}

vm_down() {
  vm_ssh root systemctl poweroff
  while pgrep -f "file=$state/system.qcow2" > /dev/null; do sleep 0.2; done
}

case ${1:-} in
  up) vm_up ;;
  down) vm_down ;;
  reset) rm -f "$state"/*.qcow2 ;;
  ssh) vm_ssh tester "${@:2}" ;;
  root) vm_ssh root "${@:2}" ;;
  copy)
    vm_ssh tester rm -f "$3"
    scp "${ssh_options[@]}" "$2" "tester@127.0.0.1:$3"
    ;;
  *)
    echo "Usage: $0 up|down|reset|ssh [command]|root [command]|copy <file> <path>" >&2
    exit 2
    ;;
esac
