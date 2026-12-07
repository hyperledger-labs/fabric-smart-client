#!/usr/bin/env bash
#
# Copyright IBM Corp. All Rights Reserved.
#
# SPDX-License-Identifier: Apache-2.0
#

set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "Usage: $0 <input-coverage-file> <output-file>"
  exit 1
fi

INPUT="$1"
OUTPUT="$2"

if [ ! -f "$INPUT" ]; then
  echo "Error: Input file '$INPUT' does not exist."
  exit 1
fi

tmp="$(mktemp)"

# Ensure temp file is cleaned up on failure
trap 'rm -f "$tmp"' EXIT

# We filter some of the files for test coverage reporting.
awk '
  # Preserve the mode line, once: concatenated profiles each carry one.
  /^mode:/ { if (!seen++) print; next }

  # Exclude main.go
  /main\.go/ { next }

  # Exclude generated protobuf files (*.pb.go)
  /\.pb\.go/ { next }

  # Exclude mock and fake packages
  /\/mocks?\// { next }      # Matches both /mock/ and /mocks/
  /\/fakes?\// { next }      # Matches both /fake/ and /fakes/
  /[^\/]*mock[^\/]*\.go:/ { next }  # Matches any file with mock in filename
  /[^\/]*fake[^\/]*\.go:/ { next }  # Matches any file with fake in filename

  # Exclude integration
  /\/integration\// { next }

  # Exclude tools and docs
  /\/tools\// { next }
  /\/docs\// { next }

  # Exclude the demos of the examples module, which are examples to read, and
  # the release tooling under scripts/: neither is framework code.
  /\/examples\// { next }
  /\/scripts\// { next }

  # Exclude shared test helpers.
  #
  # Helpers imported by other packages cannot live in _test.go files, so
  # conformance suites, benchmark bodies and node harnesses sit in plain .go
  # files: in a test-helper package, or in a *test_utils*.go file of the package
  # they help test. They are test scaffolding, not shipped code, so -- like the
  # mocks and fakes above -- they stay out of the denominator. A helper that
  # follows neither convention is counted as production code.
  /[^\/]*test_utils[^\/]*\.go:/ { next }

  # Exclude test-helper packages, by the rule of internal/layout (testHelper):
  # the package directory is testing or testpb, or its parent name followed by
  # "test", as in postgres/postgrestest. A directory such as latest/ is kept.
  {
    n = split(substr($0, 1, index($0, ".go:")), p, "/")
    if (p[n-1] == "testing" || p[n-1] == "testpb" || (n > 2 && p[n-1] == p[n-2] "test")) next
  }

  # Keep everything else
  { print }
' "$INPUT" > "$tmp"

# Atomically replace output
mv "$tmp" "$OUTPUT"

# Disable trap since mv succeeded
trap - EXIT

echo "Filtered coverage written to $OUTPUT"
