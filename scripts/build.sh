#!/usr/bin/env bash
# Builds release binaries into dist/.
#   scripts/build.sh                 every supported system
#   scripts/build.sh windows amd64   just one
# VERSION overrides the version shown at startup.
set -euo pipefail
cd "$(dirname "$0")/.."

name=flags
version=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
targets=("windows amd64" "windows arm64" "linux amd64" "linux arm64" "darwin amd64" "darwin arm64")
if [ $# -eq 2 ]; then targets=("$1 $2"); fi

mkdir -p dist
if [[ "${targets[*]}" == *darwin* && "$(go env GOVERSION)" =~ ^go1\.([0-9]+) ]] && ((BASH_REMATCH[1] < 24)); then
  echo "warning: macOS binaries need Go 1.24 or later to start on recent macOS" >&2
fi
for target in "${targets[@]}"; do
  read -r os arch <<<"$target"
  out="dist/$name-$os-$arch"
  if [ "$os" = windows ]; then out="$out.exe"; fi
  # Without cgo the result is fully static and runs on any distribution.
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch \
    go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out" .
  echo "$out  $(wc -c <"$out") bytes"
done
