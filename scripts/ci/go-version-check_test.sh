#!/usr/bin/env bash
# Tests for go-version-check.sh. Each case builds a throwaway repository
# layout and asserts the exit status and the line that explains it.
set -euo pipefail

check="$(cd "$(dirname "$0")" && pwd)/go-version-check.sh"
failures=0

new_repo() {
  local root
  root=$(mktemp -d)
  mkdir -p "$root/.github/workflows"
  printf 'module example.test/m\n\ngo 1.26.0\n\ntoolchain go%s\n' "$1" > "$root/go.mod"
  echo "$root"
}

add_setup_go() {
  local root=$1 version_line=$2
  {
    echo "      - uses: actions/setup-go@0000000000000000000000000000000000000000 # v5"
    echo "        with:"
    echo "          $version_line"
  } >> "$root/.github/workflows/ci.yml"
}

expect() {
  local name=$1 want_status=$2 want_text=$3 root=$4 output status=0
  output=$(bash "$check" "$root" 2>&1) || status=$?
  if [ "$status" -ne "$want_status" ] || ! grep -qF -- "$want_text" <<<"$output"; then
    echo "FAIL: $name: exit $status (want $want_status), output:"
    echo "$output"
    failures=$((failures + 1))
  else
    echo "ok: $name"
  fi
  rm -rf "$root"
}

root=$(new_repo 1.26.11)
add_setup_go "$root" 'go-version: "1.26.11"'
echo 'FROM golang:1.26.11-alpine AS build' > "$root/Dockerfile"
expect "everything agrees" 0 "Go 1.26.11 everywhere" "$root"

root=$(new_repo 1.26.11)
add_setup_go "$root" 'go-version: "1.26.10"'
expect "a workflow installs another Go" 1 "ci.yml: go-version 1.26.10" "$root"

root=$(new_repo 1.26.11)
add_setup_go "$root" 'go-version: "1.26.11"'
echo 'FROM golang:1.27.1-alpine@sha256:0000 AS build' > "$root/Dockerfile"
expect "a Dockerfile builds with another Go" 1 "Dockerfile: golang:1.27.1-alpine" "$root"

root=$(new_repo 1.26.11)
add_setup_go "$root" 'cache: true'
expect "setup-go without a pinned version" 1 "ci.yml: 1 setup-go steps but 0 go-version pins" "$root"

root=$(new_repo 1.26.11)
sed -i '/^toolchain/d' "$root/go.mod"
expect "go.mod without a toolchain directive" 1 "go.mod has no toolchain directive" "$root"

if [ "$failures" -ne 0 ]; then
  echo "$failures case(s) failed"
  exit 1
fi
