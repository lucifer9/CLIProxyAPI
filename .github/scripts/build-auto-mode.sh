#!/usr/bin/env bash
# Apply the maintained Claude port to a clean upstream checkout, test and package it.
set -euo pipefail

if [[ $# != 3 ]]; then
  printf 'Usage: %s UPSTREAM_CHECKOUT RELEASE_TAG OUTPUT_DIRECTORY\n' "$0" >&2
  exit 2
fi
upstream=$(cd "$1" && pwd -P)
tag=$2
out=$3
if [[ ! $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'Expected a stable upstream version tag, got %s\n' "$tag" >&2
  exit 2
fi
port=$(cd "$(dirname "$0")/../.." && pwd -P)
root=$(git -C "$upstream" rev-parse --show-toplevel)
changes=$(git -C "$upstream" status --porcelain)
if [[ $root != "$upstream" || $upstream == "$port" || -n $changes ]]; then
  printf 'Use a separate clean upstream checkout; the build applies its patch there.\n' >&2
  exit 1
fi
base=2609fdf2c93df26c4178528166f14f9248c4f1b2 # v8.1.13: baseline of the maintained port
paths=(internal/runtime/executor/claude_{executor_cloaking,executor_execute,executor_request,executor_stream,auto_mode_classifier_test}.go)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
# A private index includes new test files without staging any of the maintainer's work.
(
  export GIT_INDEX_FILE="$scratch/index"
  git -C "$port" read-tree "$base"
  git -C "$port" add -- "${paths[@]}"
  git -C "$port" diff --cached --binary --no-ext-diff --no-textconv "$base" -- "${paths[@]}"
) > "$scratch/auto-mode.patch"
git -C "$upstream" apply --index --whitespace=error "$scratch/auto-mode.patch"

sha=$(git -C "$upstream" rev-parse HEAD)
digest=$(git hash-object "$scratch/auto-mode.patch")
version="${tag#v}-auto.${digest:0:8}"
export CPA_LIVE_TEST=false
# Gate the release on the regressions carried by this patch.
go -C "$upstream" test -v -count=1 -run '^Test(Claude|Kimi)Executor_AutoModeClassifier' ./internal/runtime/executor
go -C "$upstream" build -trimpath \
  -ldflags="-s -w -X main.Version=$version -X main.Commit=$sha -X main.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o "$scratch/cli-proxy-api" ./cmd/server
cp "$upstream/LICENSE" "$upstream/config.example.yaml" "$scratch/"
printf 'upstream=%s\ncommit=%s\npatch_blob=%s\n' "$tag" "$sha" "$digest" > "$scratch/BUILD-INFO"
mkdir -p "$out"
tar -czf "$out/cli-proxy-api-$(go env GOOS)-$(go env GOARCH).tar.gz" \
  -C "$scratch" cli-proxy-api LICENSE config.example.yaml BUILD-INFO
