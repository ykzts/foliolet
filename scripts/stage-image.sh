#!/usr/bin/env bash
set -euo pipefail

version=${1:?Usage: scripts/stage-image.sh <version> <archive directory> <build context> [architectures...]}
archives=${2:?Missing archive directory}
context=${3:?Missing build context}
shift 3
if (( $# == 0 )); then
  set -- amd64 arm64
fi
for arch in "$@"; do
  destination=$context/linux_$arch
  mkdir -p "$destination"
  tar -xzf "$archives/foliolet_${version}_linux_$arch.tar.gz" -C "$destination"
done
cp "$(dirname "${BASH_SOURCE[0]}")/../Dockerfile" "$context/"
