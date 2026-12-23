#!/bin/sh
# Installs mazu and runs `mazu install` with the options given to this script:
#   curl -fsSL https://github.com/theoqueyroux/mazu/releases/latest/download/install.sh | sh
#   curl -fsSL <the same address> | sh -s -- --media /mnt/media/mazu
# That downloads the newest release and compares it with the checksum published next to it.
# Run as ./install.sh in a clone, it builds that clone instead, with Nix or Go, including the
# changes that are not committed yet.
set -eu

module=github.com/theoqueyroux/mazu
release=https://$module/releases/latest/download
go_release=1.27.5
broken='the build failed, so nothing was installed'

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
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

find_architecture() {
  case $(uname -m) in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) return 1 ;;
  esac
}

make_directory() {
  # Not in /tmp, where some systems allow no programs.
  directory=$(mktemp -d "$HOME/.mazu-install.XXXXXX")
  trap 'rm -rf "$directory"' EXIT
  trap 'exit 1' HUP INT TERM
}

download() {
  curl -fsSL --retry 3 -o "$directory/$1" "$release/$1" ||
    fail "could not download $release/$1, so nothing was installed"
}

download_release() {
  architecture=$(find_architecture) ||
    fail "there is no release for $(uname -m); in a clone, ./install.sh builds mazu instead"
  command -v curl > /dev/null || fail 'curl is missing; install it and run this again'
  name=mazu-linux-$architecture
  make_directory
  download SHA256SUMS
  download "$name"
  expected=$(sed -n "s/^\([0-9a-f]\{64\}\)  $name\$/\1/p" "$directory/SHA256SUMS")
  actual=$(sha256sum "$directory/$name" | cut -d ' ' -f 1)
  [ -n "$expected" ] && [ "$actual" = "$expected" ] ||
    fail "$name does not match its checksum, so nothing was installed; try again later"
  mazu=$directory/$name
  chmod 755 "$mazu"
}

build_with_nix() {
  # Nix leaves files out that git does not track yet, unless they are outside a clone.
  (cd "$clone" && cp -R flake.nix flake.lock nix go.mod go.sum main.go internal "$directory") ||
    return
  built=$(nix --extra-experimental-features 'nix-command flakes' \
    build --no-link --print-out-paths "path:$directory") || return
  mazu=$built/bin/mazu
}

# Go since 1.21 fetches a newer Go by itself if the source needs one.
has_go() {
  command -v go > /dev/null || return
  minor=$(go env GOVERSION | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
  [ "${minor:-0}" -ge 21 ]
}

build_with_go() {
  (cd "$clone" && GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS='' GOARCH='' \
    go build -trimpath -ldflags '-s -w' -o "$directory/mazu" .) || return
  mazu=$directory/mazu
}

explain_go() {
  architecture=$(find_architecture) ||
    fail 'a clone is built with Go 1.21 or newer; install it from https://go.dev/dl first'
  fail "a clone is built with Nix, or with Go 1.21 or newer, and neither is here.
To get Go in your home directory, run these and then this script again:

  mkdir -p ~/.local
  curl -fsSL https://go.dev/dl/go$go_release.linux-$architecture.tar.gz | tar -xz -C ~/.local
  export PATH=\"\$HOME/.local/go/bin:\$PATH\""
}

build_clone() {
  command -v nix > /dev/null || has_go || explain_go
  echo 'This can take a few minutes the first time...'
  make_directory
  if command -v nix > /dev/null; then
    build_with_nix || fail "$broken"
  else
    build_with_go || fail "$broken"
  fi
}

# Docker's own instructions for Debian and Ubuntu, with what its rootless mode needs.
print_apt_commands() {
  cat << EOF
  sudo apt update
  sudo apt install ca-certificates curl
  sudo install -m 0755 -d /etc/apt/keyrings
  sudo curl -fsSL https://download.docker.com/linux/$1/gpg -o /etc/apt/keyrings/docker.asc
  sudo chmod a+r /etc/apt/keyrings/docker.asc
  echo "deb [arch=\$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] \\
    https://download.docker.com/linux/$1 $2 stable" |
    sudo tee /etc/apt/sources.list.d/docker.list
  sudo apt update
  sudo apt install docker-ce docker-ce-cli containerd.io docker-buildx-plugin \\
    docker-compose-plugin docker-ce-rootless-extras uidmap
EOF
}

read_os_release() {
  sed -n "s/^$1=\"\{0,1\}\([a-z0-9._-]*\)\"\{0,1\}\$/\1/p" /etc/os-release 2> /dev/null || true
}

print_docker_commands() {
  distribution=$(read_os_release ID)
  codename=$(read_os_release VERSION_CODENAME)
  case $distribution in
    debian | ubuntu)
      if [ -n "$codename" ]; then
        print_apt_commands "$distribution" "$codename"
        return
      fi
      ;;
    fedora)
      cat << 'EOF'
  sudo dnf config-manager addrepo \
    --from-repofile https://download.docker.com/linux/fedora/docker-ce.repo
  sudo dnf install docker-ce docker-ce-cli containerd.io docker-buildx-plugin \
    docker-compose-plugin docker-ce-rootless-extras
EOF
      return
      ;;
    nixos)
      cat << EOF
  Add this to your configuration and rebuild:

  virtualisation.docker.rootless.enable = true;
  users.users.$(id -un).linger = true;
EOF
      return
      ;;
  esac
  cat << 'EOF'
  Follow Docker's instructions for your distribution, for Docker, Compose and rootless mode:

  https://docs.docker.com/engine/install/
  https://docs.docker.com/engine/security/rootless/
EOF
}

require_docker() {
  ! docker compose version > /dev/null 2>&1 || return 0
  fail "mazu needs Docker with its Compose plugin, which is not here. This script does not
install it. Do this, and then run the script again:

$(print_docker_commands)"
}

main() {
  [ "$(uname -s)" = Linux ] || fail 'mazu needs Linux'
  [ "$(id -u)" != 0 ] || fail 'run this as your own user, not as root'
  require_docker
  if clone=$(find_clone); then
    echo "Building YOUR WORKING COPY of mazu in $clone, with its uncommitted changes."
    build_clone
  else
    echo "Downloading the newest release of mazu from $module."
    download_release
  fi

  # `mazu install` checks the machine and then copies itself to ~/.local/bin.
  # In `curl | sh`, standard input is this script, so the answers come from the terminal.
  if [ ! -t 0 ] && (: < /dev/tty) 2> /dev/null; then
    "$mazu" install "$@" < /dev/tty
  else
    "$mazu" install "$@"
  fi
}

# The braces keep a script that was cut off from running at all.
{
  main "$@"
  exit
}
