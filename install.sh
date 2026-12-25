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
  [ "$(id -u)" != 0 ] || fail 'run this as your own user, not as root'
  system=$(uname -s)
  case $system in
    Linux) docker compose version > /dev/null 2>&1 || explain_docker ;;
    Darwin) check_mac ;;
    *) fail 'mazu needs Linux or macOS' ;;
  esac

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
  case $system-$(uname -m) in
    Linux-x86_64 | Linux-amd64) name='mazu-linux-amd64' ;;
    Linux-aarch64 | Linux-arm64) name='mazu-linux-arm64' ;;
    Darwin-arm64) name='mazu-darwin-arm64' ;;
    *)
      fail "there is no release for $system on $(uname -m); in a clone, ./install.sh builds mazu"
      ;;
  esac
  fetch SHA256SUMS "$directory/SHA256SUMS"
  fetch "$name" "$mazu"
  expected=$(sed -n "s/^\([0-9a-f]\{64\}\)  $name\$/\1/p" "$directory/SHA256SUMS")
  actual=$(checksum "$mazu" | cut -d ' ' -f 1)
  [ -n "$expected" ] && [ "$actual" = "$expected" ] ||
    fail "$name does not match its checksum, so nothing was installed; try again later"
  chmod 755 "$mazu"
}

checksum() {
  if [ "$system" = Darwin ]; then
    shasum -a 256 "$1"
  else
    sha256sum "$1"
  fi
}

fetch() {
  curl -fsSL --retry 3 -o "$2" "$release/$1" ||
    fail "could not download $release/$1, so nothing was installed"
}

build() {
  if [ "$system" = Linux ] && command -v nix > /dev/null; then
    # Nix leaves files out that git does not track yet, unless they are outside a clone.
    mkdir "$directory/source" &&
      (cd "$clone" &&
        cp -R flake.nix flake.lock nix go.mod go.sum main.go internal "$directory/source") &&
      { version > "$directory/source/version" || rm "$directory/source/version"; } &&
      built=$(nix --quiet --extra-experimental-features 'nix-command flakes' \
        build --no-link --print-out-paths "path:$directory/source") || return
    mazu=$built/bin/mazu
  elif has_go; then
    (cd "$clone" && GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS='' GOARCH='' \
      go build -trimpath -ldflags '-s -w' -o "$mazu" .)
  else
    fail "building a clone needs Nix on Linux, or Go 1.21 or newer from https://go.dev/dl"
  fi
}

# Prints the version that Go would give to the clone, so that `mazu update` knows what is newer. Nix
# does not see the repository. Fails without git or the tag of a release.
version() {
  tag=$(git -C "$clone" describe --tags --match 'v[0-9]*' --abbrev=0 2> /dev/null) || return
  commit=$(git -C "$clone" rev-parse HEAD) || return
  if [ "$(git -C "$clone" rev-parse "$tag^{commit}")" = "$commit" ]; then
    echo "$tag"
    return
  fi
  time=$(TZ=UTC0 git -C "$clone" log -1 --format=%cd --date=format-local:%Y%m%d%H%M%S) || return
  echo "${tag%.*}.$((${tag##*.} + 1))-0.$time-$(echo "$commit" | cut -c 1-12)"
}

# Go since 1.21 fetches a newer Go by itself if the source needs one.
has_go() {
  command -v go > /dev/null || return
  minor=$(go env GOVERSION | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
  [ "${minor:-0}" -ge 21 ]
}

check_mac() {
  [ "$(uname -m)" = arm64 ] || fail 'mazu needs a Mac with Apple silicon'
  # New terminals of a fresh Homebrew or Docker know these, the one that is open may not.
  PATH=$PATH:/opt/homebrew/bin:/usr/local/bin:/Applications/Docker.app/Contents/Resources/bin
  docker compose version > /dev/null 2>&1 && return
  if [ -e /Applications/Docker.app ]; then
    fail 'Docker Desktop has not been set up. Open it, accept its terms, and run this again:

  open -a Docker'
  fi
  if command -v brew > /dev/null; then
    fail "Docker Desktop is missing. I${docker_steps#Then i}"
  fi
  # The command is for the user to run, so nothing expands here.
  # shellcheck disable=SC2016
  fail 'Docker Desktop is missing, and Homebrew, which installs it. Install Homebrew first:

  /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"

'"Do what it says at its end about your PATH. $docker_steps"
}

docker_steps='Then install Docker, open it once and accept its terms:

  brew install --cask docker-desktop
  open -a Docker

Then run this again.'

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
