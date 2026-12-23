#!/usr/bin/env bash
# Builds the files of a release into dist/ and publishes nothing. Use it inside `nix develop`.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

rm -rf dist
mkdir dist
for architecture in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$architecture \
    go build -trimpath -ldflags '-s -w' -o "dist/pira-linux-$architecture" .
done
cp install.sh dist/
cd dist
sha256sum pira-linux-* > SHA256SUMS
