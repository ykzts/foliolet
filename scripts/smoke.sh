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
  chmod u+rwx "$workdir/seed" 2>/dev/null || true
  rm -rf "$workdir"
}
trap cleanup EXIT

mkdir "$workdir/seed"
seed=${2:-"$workdir/seed"}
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
kill -TERM "$pid"
wait "$pid"
pid=

if "$binary" serve --seed "$workdir/missing" --addr 127.0.0.1:0 >"$workdir/stdout" 2>"$workdir/stderr"; then
  echo "Expected startup to fail with a missing seed" >&2
  exit 1
fi
test ! -s "$workdir/stdout"
test -s "$workdir/stderr"

chmod 000 "$workdir/seed"
if [[ ! -r "$workdir/seed" ]]; then
  if "$binary" serve --seed "$workdir/seed" --addr 127.0.0.1:0 >"$workdir/stdout" 2>"$workdir/stderr"; then
    echo "Expected startup to fail with an unreadable seed" >&2
    exit 1
  fi
  test ! -s "$workdir/stdout"
  test -s "$workdir/stderr"
fi
