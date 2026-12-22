#!/bin/sh
# Build and package the Android/arm64 binary with skills and notices.
set -eu

version=${1:-0.2.1-go.1}
root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
cd "$root"
out="ANDROID/arm64/dist"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -trimpath \
  -o "$stage/terminal-use" ./ANDROID/arm64/src/cmd/terminal-use
cp README.md LICENSE NOTICE "$stage/"
cp -R skills "$stage/skills"

mkdir -p "$out"
archive="$out/terminal-use-$version-android-arm64.tar.gz"
tar -czf "$archive" -C "$stage" .
sha256sum "$archive" > "$archive.sha256"
echo "release=$archive"
