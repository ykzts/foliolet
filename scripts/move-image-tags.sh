#!/usr/bin/env bash
set -euo pipefail

image=${1:?Usage: scripts/move-image-tags.sh <image> <version>}
version=${2:?Missing version of the pushed image, such as 1.2.3}

if [[ "$version" == *-* ]]; then
  echo "$version is a prerelease and moves no tags"
  exit 0
fi

# Prints the version of the image that a tag points to, or nothing if the tag does not exist.
tagged_version() {
  local ref=$1 output
  if ! output=$(docker buildx imagetools inspect "$ref" --format '{{json .Image}}' 2>&1); then
    if [[ "$output" == *"$ref: not found" ]]; then
      return
    fi
    printf '%s\n' "$output" >&2
    return 1
  fi
  jq -r '."linux/amd64".config.Labels."org.opencontainers.image.version" // error("no version label")' <<<"$output"
}

for tag in latest "${version%.*}"; do
  current=$(tagged_version "$image:$tag")
  newest=$(printf '%s\n' "$current" "$version" | sort -V | tail -n 1)
  if [[ "$newest" != "$version" ]]; then
    echo "$tag stays at $current"
    continue
  fi
  docker buildx imagetools create --tag "$image:$tag" "$image:$version"
done
