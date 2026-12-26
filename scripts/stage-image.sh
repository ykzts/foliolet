#!/usr/bin/env bash
set -euo pipefail

version=${1:?Usage: scripts/stage-image.sh <version> <archive directory> <build context>}
archives=${2:?Missing archive directory}
context=${3:?Missing build context}
for arch in amd64 arm64; do
  destination=$context/linux_$arch
  mkdir -p "$destination"
  tar -xzf "$archives/foliolet_${version}_linux_$arch.tar.gz" -C "$destination"
done
cp "$(dirname "${BASH_SOURCE[0]}")/../Dockerfile" "$context/"
