#!/usr/bin/env bash
set -euo pipefail

version=${1:?Usage: scripts/package-release.sh <version> <os> <arch> <output directory>}
target_os=${2:?Missing target OS}
target_arch=${3:?Missing target architecture}
output=${4:?Missing output directory}
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Expected a version such as v1.2.3" >&2
  exit 1
fi
case "$target_os/$target_arch" in
  linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;;
  *) echo "Unsupported release platform: $target_os/$target_arch" >&2; exit 1 ;;
esac
mkdir -p "$output"
output=$(cd "$output" && pwd)
cd "$(dirname "${BASH_SOURCE[0]}")/.."

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
stem=foliolet_${version}_${target_os}_${target_arch}
bundle=$stage/$stem
mkdir "$bundle"
binary=foliolet
if [[ "$target_os" == "windows" ]]; then
  binary=foliolet.exe
fi

export CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch"
python3 scripts/release-notices.py "$bundle/THIRD_PARTY_NOTICES.txt" "$stage/overlay.json"
go build -mod=readonly -buildvcs=false -trimpath -overlay="$stage/overlay.json" -o "$bundle/$binary" ./cmd/foliolet
cp LICENSE "$bundle/"
schemas=(schemas/*.schema.json)
mkdir "$bundle/schemas"
cp "${schemas[@]}" "$bundle/schemas/"

if [[ "$target_os" == "windows" ]]; then
  archive=$output/$stem.zip
  (cd "$bundle" && zip -q "$archive" LICENSE THIRD_PARTY_NOTICES.txt "$binary" "${schemas[@]}")
else
  archive=$output/$stem.tar.gz
  tar -czf "$archive" -C "$bundle" LICENSE THIRD_PARTY_NOTICES.txt "$binary" "${schemas[@]}"
fi
printf '%s\n' "$archive"
