#!/usr/bin/env bash
# Reads changed file names on stdin and prints whether the Jellyfin integration
# tests need to run: the job always starts, so it can be a required check.
set -euo pipefail

if grep -Eq '^(internal/(jellyfin|ingest|outbound|domain/(play|upstream|netpolicy)|crypto|testfake/fixture)/|test/integration/|scripts/ci/jellyfin-(up|upgrade)\.sh$|\.github/workflows/integration\.yml$|go\.(mod|sum)$)'; then
  echo true
else
  echo false
fi
