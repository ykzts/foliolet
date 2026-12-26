#!/usr/bin/env bash
set -euo pipefail

binary=${1:?Usage: scripts/smoke.sh <foliolet binary> [seed directory]}
workdir=$(mktemp -d)
pid=
cleanup() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
  fi
  chmod u+rwx "$workdir/unreadable" 2>/dev/null || true
  rm -rf "$workdir"
}
trap cleanup EXIT

seed=${2:-"$(dirname "${BASH_SOURCE[0]}")/../testdata/seeds/empty"}
touch "$workdir/stdout" "$workdir/stderr"
"$binary" serve --seed "$seed" --addr 127.0.0.1:0 >"$workdir/stdout" 2>"$workdir/stderr" &
pid=$!

addr=
for ((attempt = 0; attempt < 100; attempt++)); do
  addr=$(sed -n 's/^FOLIOLET_ADDR=//p' "$workdir/stdout")
  if [[ -n "$addr" ]]; then
    break
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    break
  fi
  sleep 0.05
done
if [[ -z "$addr" ]]; then
  cat "$workdir/stderr" >&2
  echo "Foliolet did not report its bound address" >&2
  exit 1
fi
curl --fail --silent --show-error --max-time 5 "http://$addr/healthz"
"$binary" healthcheck --addr "$addr"
kill -TERM "$pid"
wait "$pid"
pid=
if "$binary" healthcheck --addr "$addr" 2>/dev/null; then
  echo "Expected the health check to fail for a stopped process" >&2
  exit 1
fi

expect_seed_failure() {
  local path=$1
  if "$binary" serve --seed "$path" --addr 127.0.0.1:0 >"$workdir/stdout" 2>"$workdir/stderr"; then
    echo "Expected startup to fail for seed $path" >&2
    exit 1
  fi
  test ! -s "$workdir/stdout"
  test -s "$workdir/stderr"
}

expect_seed_failure "$workdir/missing"
mkdir "$workdir/invalid"
printf '{\n' >"$workdir/invalid/seed.json"
expect_seed_failure "$workdir/invalid"

mkdir "$workdir/unreadable"
cp "$seed/seed.json" "$workdir/unreadable/seed.json"
chmod 000 "$workdir/unreadable"
if [[ ! -r "$workdir/unreadable" ]]; then
  expect_seed_failure "$workdir/unreadable"
fi
