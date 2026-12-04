#!/usr/bin/env bash
# Finds and runs every fuzz target in a tree.
#
#   fuzz.sh list [root]            one "directory Target" line each
#   fuzz.sh run <duration> [root]  fuzzes each for the duration, such as 30s
#   fuzz.sh needed [root]          reads changed file names on stdin and prints
#                                  whether they touch a package with a target
#
# list and run fail when the tree has no targets: a fuzz job that fuzzes nothing
# must not pass.
set -euo pipefail

usage() {
  echo "usage: fuzz.sh list [root] | run <duration> [root] | needed [root]" >&2
  exit 2
}

targets() {
  local found
  # The names go test takes for fuzz targets: Fuzz not followed by a small letter.
  found=$(cd "$1" && grep -rE --include='*_test.go' --exclude-dir=testdata --exclude-dir=.git --exclude-dir=node_modules \
    '^func Fuzz([^a-z(][[:alnum:]_]*)?\([[:alnum:]_]+ \*testing\.F\)' . |
    sed -E 's|^\./||; s|^([^:]*):func ([[:alnum:]_]+).*|\1 \2|' |
    awk '{ dir = $1; if (!sub(/\/[^\/]*$/, "", dir)) dir = "."; print dir, $2 }' |
    LC_ALL=C sort) || true
  if [ -z "$found" ]; then
    echo "no fuzz targets in $1" >&2
    return 1
  fi
  printf '%s\n' "$found"
}

run() {
  local duration=$1 root=$2 found dir target out failed=0
  found=$(targets "$root")
  out=$(mktemp)
  while read -r dir target; do
    echo "== $target in $dir for $duration"
    if ! (cd "$root" && go test "./$dir" -run '^$' -fuzz "^$target\$" -fuzztime "$duration") </dev/null 2>&1 | tee "$out"; then
      failed=1
    elif ! grep -q '^fuzz: elapsed' "$out"; then
      # go test passes when the pattern matches nothing it builds.
      echo "$target did not run"
      failed=1
    fi
  done <<<"$found"
  rm -f "$out"
  if [ "$failed" = 1 ]; then
    echo "A crashing input is under testdata/fuzz: commit it with the fix, as a regression test." >&2
  fi
  return "$failed"
}

needed() {
  local root=$1 changed dirs file dir
  changed=$(cat)
  dirs=$(targets "$root" | cut -d' ' -f1 | sort -u)
  while read -r file; do
    case $file in
      go.mod | go.sum | scripts/ci/fuzz.sh | .github/workflows/fuzz.yml)
        echo true
        return
        ;;
    esac
    while read -r dir; do
      if [[ $dir == . && $file == *.go && $file != */* ]] || [[ $file == "$dir"/* ]]; then
        echo true
        return
      fi
    done <<<"$dirs"
  done <<<"$changed"
  echo false
}

case ${1:-} in
  list) targets "${2:-.}" ;;
  run) run "${2:?$(usage)}" "${3:-.}" ;;
  needed) needed "${2:-.}" ;;
  *) usage ;;
esac
