#!/usr/bin/env bash
# Runs every check a commit must pass. Use it inside `nix develop`.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

mapfile -t files < <(git ls-files --cached --others --exclude-standard)
max_line=100

fail() {
  printf 'check: %s\n' "$1" >&2
  exit 1
}

# A line may exceed the limit only for a URL or an image digest, or in a drawing.
check_line_length() {
  local long
  long=$(awk -v max="$max_line" '
    FILENAME ~ /(^|\/)(go\.sum|flake\.lock|[^/]+\.svg)$/ { next }
    length($0) > max && !/https?:\/\/|@sha256:/ { print FILENAME ":" FNR }
  ' "${files[@]}")
  [[ -z $long ]] || fail "lines over $max_line characters:"$'\n'"$long"
}

select_files() {
  printf '%s\n' "${files[@]}" | grep -E "$1" || true
}

mapfile -t go_files < <(select_files '\.go$')
mapfile -t nix_files < <(select_files '\.nix$')
mapfile -t shell_files < <(select_files '\.sh$')

check_line_length
unformatted=$(gofmt -l "${go_files[@]}")
[[ -z $unformatted ]] || fail "run gofmt on:"$'\n'"$unformatted"
nixfmt --check "${nix_files[@]}"
shellcheck "${shell_files[@]}"
for system in linux darwin; do
  # The tests run on this system; for the other one, this at least compiles them.
  GOOS=$system CGO_ENABLED=0 go vet ./...
  GOOS=$system CGO_ENABLED=0 staticcheck ./...
done
CGO_ENABLED=1 go test -race ./...
