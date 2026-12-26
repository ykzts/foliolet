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

port=8080
options=()

# Replaces the running container and sets addr to its published address.
start() {
  if [[ -n "$container" ]]; then
    docker rm -f "$container" >/dev/null
    container=
  fi
  container=$(docker run --detach --read-only \
    --publish "127.0.0.1::$port" \
    --mount "type=bind,source=$seed,target=/seed,readonly" \
    "${options[@]}" "$image" "$@")
  addr=$(docker port "$container" "$port/tcp")
  for ((attempt = 0; attempt < 150; attempt++)); do
    if [[ "$(docker inspect "$container" --format '{{.State.Health.Status}}')" == healthy ]]; then
      return
    fi
    sleep 0.1
  done
  docker logs "$container"
  docker inspect "$container" --format '{{json .State}}'
  echo "Foliolet container did not become healthy" >&2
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

# The health checks accept clients outside the container and any Host.
for endpoint in healthz __foliolet/livez __foliolet/readyz; do
  expect_status 204 --header 'Host: attacker.example' "http://$addr/$endpoint"
  expect_status 204 --head "http://$addr/$endpoint"
done
if docker exec "$container" /usr/local/bin/foliolet healthcheck --addr 127.0.0.1:9 2>/dev/null; then
  echo "Expected the health check to fail for an unused address" >&2
  exit 1
fi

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

# Drafts are only available from the published preview port.
options=(--publish 127.0.0.1::8081)
start serve --seed /seed --addr 0.0.0.0:8080 --preview-addr 0.0.0.0:8081
draft=spaces/fixtures/environments/main/entries/draft
expect_status 404 "http://$addr/$draft"
expect_status 200 "http://$(docker port "$container" 8081/tcp)/$draft"

# The health check of the image follows another port.
port=9090
options=(--env FOLIOLET_HEALTHCHECK_ADDR=127.0.0.1:9090)
start serve --seed /seed --addr 0.0.0.0:9090
expect_status 204 "http://$addr/__foliolet/readyz"
