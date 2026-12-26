#!/usr/bin/env bash
set -euo pipefail

image=${1:?Usage: scripts/smoke-image.sh <image>}
fixtures=$(cd "$(dirname "${BASH_SOURCE[0]}")/../testdata/seeds" && pwd)
seed=$(mktemp -d)
container=
cleanup() {
  if [[ -n "$container" ]]; then
    docker rm -f "$container" >/dev/null
  fi
  rm -rf "$seed"
}
trap cleanup EXIT
mkdir "$seed/local-files"
cp -R "$fixtures/populated/." "$seed/"
cp -R "$fixtures/local-files/." "$seed/local-files/"
chmod -R a+rX "$seed"

# Replaces the running container and sets addr to its published address.
start() {
  if [[ -n "$container" ]]; then
    docker rm -f "$container" >/dev/null
    container=
  fi
  container=$(docker run --detach --read-only \
    --publish 127.0.0.1::8080 \
    --mount "type=bind,source=$seed,target=/seed,readonly" \
    "$image" "$@")
  addr=$(docker port "$container" 8080/tcp)
  for ((attempt = 0; attempt < 100; attempt++)); do
    if curl --fail --silent --max-time 1 "http://$addr/healthz"; then
      return
    fi
    sleep 0.05
  done
  docker logs "$container"
  echo "Foliolet container did not become ready" >&2
  exit 1
}

expect_status() {
  local want=$1 got
  shift
  got=$(curl --silent --show-error --max-time 5 --output /dev/null --write-out '%{http_code}' "$@")
  if [[ "$got" != "$want" ]]; then
    echo "Expected HTTP $want but got $got: $*" >&2
    exit 1
  fi
}

# Creates an entry and prints the path that inspects the deliveries of its event.
create_entry() {
  curl --fail --silent --show-error --max-time 5 --output /dev/null \
    --write-out '/__foliolet/deliveries/%header{x-foliolet-event}' \
    --request PUT \
    --header 'Accept: application/vnd.contentful.management.v1+json' \
    --header 'X-Contentful-Content-Type: article' \
    --data '{"fields":{}}' \
    "http://$addr/spaces/fixtures/environments/main/entries/smoke"
}
reset=(--request POST --header 'X-Foliolet-Control: reset')

start
curl --fail --silent --show-error --max-time 5 \
  "http://$addr/spaces/fixtures/environments/main/entries/intro" |
  jq -e '.fields.title == "A tiny catalog"' >/dev/null
test "$(docker image inspect "$image" --format '{{.Config.User}}')" = "65532:65532"
docker run --rm --network none "$image" licenses | grep "modernc.org/sqlite" >/dev/null

# The controls reject clients outside the container by default.
event=$(create_entry)
expect_status 404 "http://$addr$event"
expect_status 404 "${reset[@]}" "http://$addr/__foliolet/reset"

start serve --seed /seed --addr 0.0.0.0:8080 --allow-external-controls
event=$(create_entry)
expect_status 200 "http://$addr$event"
expect_status 404 --header 'Host: attacker.example' "http://$addr$event"
expect_status 204 "${reset[@]}" "http://$addr/__foliolet/reset"
expect_status 404 "http://$addr$event"

# The URLs of local asset files use the published port.
start serve --seed /seed/local-files --addr 0.0.0.0:8080
url=$(curl --fail --silent --show-error --max-time 5 \
  "http://$addr/spaces/fixtures/environments/main/assets/card" | jq -r '.fields.file.url')
[[ "$url" == "http://$addr/files/"* ]]
curl --fail --silent --show-error --max-time 5 "$url" | cmp "$fixtures/local-files/files/cards/card.png" -
