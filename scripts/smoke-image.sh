#!/usr/bin/env bash
set -euo pipefail

image=${1:?Usage: scripts/smoke-image.sh <image>}
fixture=$(cd "$(dirname "${BASH_SOURCE[0]}")/../testdata/seeds/populated" && pwd)
seed=$(mktemp -d)
container=
cleanup() {
  if [[ -n "$container" ]]; then
    docker rm -f "$container" >/dev/null
  fi
  rm -rf "$seed"
}
trap cleanup EXIT
cp -R "$fixture/." "$seed/"
chmod -R a+rX "$seed"
container=$(docker run --detach --read-only \
  --publish 127.0.0.1::8080 \
  --mount "type=bind,source=$seed,target=/seed,readonly" \
  "$image")

addr=$(docker port "$container" 8080/tcp)
for ((attempt = 0; attempt < 100; attempt++)); do
  if curl --fail --silent --max-time 1 "http://$addr/healthz"; then
    curl --fail --silent --show-error --max-time 5 \
      "http://$addr/spaces/fixtures/environments/main/entries/intro" |
      jq -e '.fields.title == "A tiny catalog"' >/dev/null
    test "$(docker image inspect "$image" --format '{{.Config.User}}')" = "65532:65532"
    docker run --rm --network none "$image" licenses | grep "modernc.org/sqlite" >/dev/null
    exit 0
  fi
  sleep 0.05
done
docker logs "$container"
echo "Foliolet container did not become ready" >&2
exit 1
