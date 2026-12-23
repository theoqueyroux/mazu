#!/bin/sh
# Downloads pira, checks the file and runs `pira install` with the options given to this script:
#   curl -fsSL <address>/install.sh | sh -s -- --media /mnt/media/pira
# PIRA_URL is another place to download from.
set -eu

url=${PIRA_URL:-https://github.com/theoqueyroux/pira/releases/latest/download}

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

download() {
  curl -fsSL --proto-redir '=https' -o "$directory/$1" "$url/$1" || fail "cannot download $url/$1"
}

main() {
  [ "$(uname -s)" = Linux ] || fail 'pira needs Linux'
  case $(uname -m) in
    x86_64 | amd64) file=pira-linux-amd64 ;;
    aarch64 | arm64) file=pira-linux-arm64 ;;
    *) fail "there is no pira for $(uname -m)" ;;
  esac
  for command in curl sha256sum; do
    command -v "$command" > /dev/null || fail "$command is missing; install it first"
  done

  # Not in /tmp, where some systems allow no programs.
  directory=$(mktemp -d "$HOME/.pira-install.XXXXXX")
  trap 'rm -rf "$directory"' EXIT
  trap 'exit 1' HUP INT TERM
  download "$file"
  download SHA256SUMS
  (cd "$directory" && grep " $file\$" SHA256SUMS | sha256sum -c - > /dev/null 2>&1) \
    || fail "$file is damaged; try again"
  chmod +x "$directory/$file"

  # In `curl | sh`, standard input is this script, so the answers come from the terminal.
  if [ ! -t 0 ] && (: < /dev/tty) 2> /dev/null; then
    "$directory/$file" install "$@" < /dev/tty
  else
    "$directory/$file" install "$@"
  fi
}

# The braces keep a script that was cut off from running at all.
{
  main "$@"
  exit
}
