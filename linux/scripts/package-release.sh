#!/bin/sh
# Build one Linux architecture and package the binary with skills and notices.
set -eu

arch=${1:-arm64}
version=${2:-0.2.1-go.1}
case "$arch" in
  amd64|arm64) ;;
  *) echo "usage: $0 [amd64|arm64] [version]" >&2; exit 2 ;;
esac

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"
out="linux/$arch/dist"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
  -o "$stage/terminal-use" ./linux/common/src/cmd/terminal-use
cp README.md LICENSE NOTICE "$stage/"
cp -R skills "$stage/skills"

mkdir -p "$out"
archive="$out/terminal-use-$version-linux-$arch.tar.gz"
tar -czf "$archive" -C "$stage" .
sha256sum "$archive" > "$archive.sha256"
echo "release=$archive"
