#!/bin/sh
# Build the Linux binary for one architecture into linux/<arch>/bin/.
set -eu

arch=${1:-arm64}
case "$arch" in
  amd64|arm64) ;;
  *) echo "usage: $0 [amd64|arm64]" >&2; exit 2 ;;
esac

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"
mkdir -p "linux/$arch/bin"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
  -o "linux/$arch/bin/terminal-use-linux-$arch" \
  ./linux/common/src/cmd/terminal-use
