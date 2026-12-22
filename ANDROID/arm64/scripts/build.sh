#!/bin/sh
# Build the Android/arm64 binary into ANDROID/arm64/bin/.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
cd "$root"
mkdir -p ANDROID/arm64/bin
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -trimpath \
  -o ANDROID/arm64/bin/terminal-use-android-arm64 \
  ./ANDROID/arm64/src/cmd/terminal-use
