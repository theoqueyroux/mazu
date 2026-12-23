#!/bin/sh
# Builds pira from its source and runs `pira install` with the options given to this script:
#   curl -fsSL <address>/install.sh | sh -s -- --media /mnt/media/pira
# It needs Nix or Go, and checks what those download against the checksums of this version.
set -eu

version=v0.1.0
module=github.com/theoqueyroux/pira
go_release=1.27.5
broken='the build failed, so nothing was installed'

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

build_with_nix() {
  built=$(nix --extra-experimental-features 'nix-command flakes' \
    build --no-link --print-out-paths "github:${module#*/}/$version") || return
  pira=$built/bin/pira
}

# Go since 1.21 fetches a newer Go by itself if the source needs one.
has_go() {
  command -v go > /dev/null || return
  minor=$(go env GOVERSION | sed -n 's/^go1\.\([0-9]*\).*/\1/p')
  [ "${minor:-0}" -ge 21 ]
}

build_with_go() {
  # Not in /tmp, where some systems allow no programs.
  directory=$(mktemp -d "$HOME/.pira-install.XXXXXX")
  trap 'rm -rf "$directory"' EXIT
  trap 'exit 1' HUP INT TERM
  GOBIN=$directory GOTOOLCHAIN=auto CGO_ENABLED=0 GOOS='' GOARCH='' \
    go install -trimpath -ldflags '-s -w' "$module@$version" || return
  pira=$directory/pira
}

explain_go() {
  case $(uname -m) in
    x86_64 | amd64) architecture=amd64 ;;
    aarch64 | arm64) architecture=arm64 ;;
    *) fail 'pira is built with Go 1.21 or newer; install it from https://go.dev/dl first' ;;
  esac
  fail "pira is built with Go 1.21 or newer, or with Nix, and neither is here.
To get Go in your home directory, run these and then this script again:

  mkdir -p ~/.local
  curl -fsSL https://go.dev/dl/go$go_release.linux-$architecture.tar.gz | tar -xz -C ~/.local
  export PATH=\"\$HOME/.local/go/bin:\$PATH\""
}

main() {
  [ "$(uname -s)" = Linux ] || fail 'pira needs Linux'
  command -v nix > /dev/null || has_go || explain_go
  echo 'Building pira, which can take a few minutes the first time...'
  if command -v nix > /dev/null; then
    build_with_nix || fail "$broken"
  else
    build_with_go || fail "$broken"
  fi

  # In `curl | sh`, standard input is this script, so the answers come from the terminal.
  if [ ! -t 0 ] && (: < /dev/tty) 2> /dev/null; then
    "$pira" install "$@" < /dev/tty
  else
    "$pira" install "$@"
  fi
}

# The braces keep a script that was cut off from running at all.
{
  main "$@"
  exit
}
