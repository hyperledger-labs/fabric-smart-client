#!/usr/bin/env bash
#
# Copyright IBM Corp. All Rights Reserved.
#
# SPDX-License-Identifier: Apache-2.0
#
# generate.sh [--local] VERSION [DIR] writes the storage fixtures of FSC release
# VERSION into DIR, by default VERSION/ next to this script: it builds and runs
# generate.go against that release (Postgres runs in a Docker container), and
# writes SHA256SUMS. See README.md. With --local, and for a release whose tag
# has dump.go, dump.go from this checkout starts Postgres, runs the release's
# generate.go against it and dumps the database with migratetest.DumpPostgres;
# v0.32.0 and v0.33.0 run their own generate.go, which dumps Postgres itself.
#
# The Fabric SQL drivers generate.go uses are internal from v0.32.0 on, so it
# runs inside the FSC module: with --local in the repository checkout this script
# is in, which is how a release PR adds the fixtures of the release it is about
# to tag, and otherwise the tag's own generate.go in a git worktree of the
# VERSION tag. A release before v0.32.0 has the old package layout: its own
# generate.go (v0.28.0 and later) runs in a temporary module that requires
# VERSION from the Go module proxy.
set -euo pipefail

usage="usage: generate.sh [--local] VERSION [DIR], e.g. v0.32.0"
local=false
if [[ "${1:-}" == "--local" ]]; then
  local=true
  shift
fi
version=${1:?$usage}
here=$(cd "$(dirname "$0")" && pwd)
out=${2:-$here/$version}
mkdir -p "$out"
out=$(cd "$out" && pwd) # absolute: go run below runs in another directory
root=$(git -C "$here" rev-parse --show-toplevel)
rel=${here#"$root"/} # this directory, relative to the repository root
module=github.com/hyperledger-labs/fabric-smart-client

# Postgres runs the image make pull-images-database pulls, unless POSTGRES_IMAGE
# names another.
if [[ -z "${POSTGRES_IMAGE:-}" ]]; then
  pg=$(sed -n 's/^POSTGRES_VERSION ?= //p' "$root/Makefile")
  export POSTGRES_IMAGE="docker.io/library/postgres:${pg:?generate.sh: no POSTGRES_VERSION in $root/Makefile}"
fi

work=$(mktemp -d)
worktree=""
cleanup() {
  [[ -z "$worktree" ]] || git -C "$root" worktree remove --force "$worktree"
  rm -rf "$work"
}
trap cleanup EXIT

# before_v032 tells whether VERSION is older than v0.32.0.
before_v032() {
  [[ "$version" != v0.32.0 && "$(printf '%s\n' "$version" v0.32.0 | sort -V | head -n1)" == "$version" ]]
}

if $local; then
  (cd "$root" && go run "./$rel/dump.go" "$out" "$root" go run "./$rel/generate.go" "$out")
elif ! before_v032; then
  worktree="$work/fsc"
  git -C "$root" worktree add --quiet --detach "$worktree" "$version"
  # ponytail: assumes the tag keeps this script's directory ($rel); a later move of
  # testdata/ needs a per-release path here.
  if [[ -f "$worktree/$rel/dump.go" ]]; then
    (cd "$root" && go run "./$rel/dump.go" "$out" "$worktree" go run "./$rel/generate.go" "$out")
  else
    # v0.32.0 and v0.33.0 have no dump.go: their generate.go dumps Postgres itself.
    (cd "$worktree" && go run "./$rel/generate.go" "$out")
  fi
else
  old=platform/fabric/services/db/driver/sql/testdata/generate.go
  git -C "$root" show "$version:$old" > "$work/main.go" 2>/dev/null ||
    { echo "generate.sh: $version has no $old (it exists from v0.28.0 on)" >&2; exit 1; }
  sed -i.bak '1,2d' "$work/main.go" && rm "$work/main.go.bak" # drop the go:build ignore line
  (
    cd "$work"
    go mod init fixturegen >/dev/null 2>&1
    go get "$module@$version" >/dev/null
    go mod tidy >/dev/null
    go run . "$out"
  )
fi
(cd "$out" && shasum -a 256 fsc.sqlite fsc.postgres.json > SHA256SUMS)
echo "fixtures for $version written to $out"
