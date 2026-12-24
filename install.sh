#!/bin/sh
# Installs mazu. Options go to `mazu install`, and with --media it asks nothing:
#   curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh |
#     sh -s -- --media /mnt/hdd/mazu
# Alone it installs the newest release. In a clone, ./install.sh builds that clone, with Nix or Go
# and with changes that are not committed yet.
set -eu

module=github.com/theoqueyroux/mazu
release=https://$module/releases/latest/download

main() {
  [ "$(uname -s)" = Linux ] || fail 'mazu needs Linux'
  [ "$(id -u)" != 0 ] || fail 'run this as your own user, not as root'
  docker compose version > /dev/null 2>&1 || explain_docker

  # Not in /tmp, where some systems allow no programs.
  directory=$(mktemp -d "$HOME/.mazu-install.XXXXXX")
  trap 'rm -rf "$directory"' EXIT
  trap 'exit 1' HUP INT TERM
  mazu=$directory/mazu

  if clone=$(find_clone); then
    echo "building mazu from $clone"
    build || fail 'the build failed, so nothing was installed'
  else
    echo 'downloading mazu'
    download
  fi

  # In `curl | sh`, standard input is this script, so answers come from the terminal.
  if [ ! -t 0 ] && (: < /dev/tty) 2> /dev/null; then
    "$mazu" install "$@" < /dev/tty
  else
    "$mazu" install "$@"
  fi
}

# Prints the clone that this script lies in. Piped into sh, it lies nowhere.
find_clone() {
  case $0 in
    install.sh | */install.sh) folder=$(cd "$(dirname "$0")" && pwd) || return ;;
    *) return 1 ;;
  esac
  [ -e "$folder/.git" ] && grep -qx "module $module" "$folder/go.mod" 2> /dev/null || return
  printf '%s\n' "$folder"
}

download() {
  case $(uname -m) in
    x86_64 | amd64) name='mazu-linux-amd64' ;;
    aarch64 | arm64) name='mazu-linux-arm64' ;;
    *) fail "there is no release for $(uname -m); in a clone, ./install.sh builds mazu instead" ;;
  esac
  fetch SHA256SUMS "$directory/SHA256SUMS"
  fetch "$name" "$mazu"
  expected=$(sed -n "s/^\([0-9a-f]\{64\}\)  $name\$/\1/p" "$directory/SHA256SUMS")
  actual=$(sha256sum "$mazu" | cut -d ' ' -f 1)
  [ -n "$expected" ] && [ "$actual" = "$expected" ] ||
    fail "$name does not match its checksum, so nothing was installed; try again later"
  chmod 755 "$mazu"
}

fetch() {
  curl -fsSL --retry 3 -o "$2" "$release/$1" ||
    fail "could not download $release/$1, so nothing was installed"
}

build() {
  if command -v nix > /dev/null; then
    # Nix leaves files out that git does not track yet, unless they are outside a clone.
    mkdir "$directory/source" &&
      (cd "$clone" &&
        cp -R flake.nix flake.lock nix go.mod go.sum main.go internal "$directory/source") &&
      built=$(nix --quiet --extra-experimental-features 'nix-command flakes' \
        build --no-link --print-out-paths "path:$directory/source") || return
    mazu=$built/bin/mazu
  elif has_go; then
    (cd "$clone" && GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS='' GOARCH='' \
      go build -trimpath -ldflags '-s -w' -o "$mazu" .)
  else
    fail 'building a clone needs Nix, or Go 1.21 or newer from https://go.dev/dl'
  fi
}

# Go since 1.21 fetches a newer Go by itself if the source needs one.
has_go() {
  command -v go > /dev/null || return
  minor=$(go env GOVERSION | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
  [ "${minor:-0}" -ge 21 ]
}

explain_docker() {
  if [ -e /etc/NIXOS ]; then
    fail "Docker with Compose is missing. Add this to your configuration and rebuild:

  virtualisation.docker.rootless.enable = true;
  users.users.$(id -un).linger = true;"
  fi
  fail 'Docker with Compose is missing. Install it with the script from Docker:

  curl -fsSL https://get.docker.com | sudo sh

For other ways, see https://docs.docker.com/engine/install. Then run this again.'
}

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

# The braces keep a script that was cut off from running at all.
{
  main "$@"
  exit
}
