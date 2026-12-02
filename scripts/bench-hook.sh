#!/bin/sh
# Measure the latency of `bopeep hook Stop` with hyperfine.
# Builds into a temporary directory and writes events to a temporary state dir.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

(cd "$root" && go build -o "$tmp/bopeep" ./cmd/bopeep)

XDG_STATE_HOME="$tmp/state" hyperfine -N --warmup 20 --runs 200 \
	--input "$root/internal/hook/testdata/stop.json" \
	"$tmp/bopeep hook Stop"
