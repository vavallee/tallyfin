#!/usr/bin/env bash
# Tests for fuzz.sh, over throwaway modules.
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/fuzz.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0

fail() {
  echo "FAIL: $*"
  failed=1
}

# module <name>: an empty module; add <name> <dir> <Target> <body> [header].
module() {
  mkdir -p "$work/$1"
  printf 'module example.invalid/%s\n\ngo 1.26\n' "$1" >"$work/$1/go.mod"
}

add() {
  mkdir -p "$work/$1/$2"
  printf '%s\npackage p\n\nimport "testing"\n\nfunc %s(f *testing.F) {\n\tf.Add([]byte("a"))\n\tf.Fuzz(func(t *testing.T, b []byte) { %s })\n}\n' \
    "${5:-}" "$3" "$4" >"$work/$1/$2/${3,,}_test.go"
}

# expect <want status> <name> <command...>: runs fuzz.sh, keeping its output.
expect() {
  local want=$1 name=$2 got=0
  shift 2
  out=$(bash "$script" "$@" 2>&1) || got=1
  [ "$got" = "$want" ] || fail "$name: exit $got, want $want: $out"
}

module none
mkdir -p "$work/none/a"
printf 'package a\n\nimport "testing"\n\nfunc Fuzzy(t *testing.T) {}\n' >"$work/none/a/a_test.go"
add none testdata/x FuzzFixture ''
expect 1 "listing a tree without targets" list "$work/none"
expect 1 "running a tree without targets" run 1s "$work/none"
grep -q "no fuzz targets" <<<"$out" || fail "not the reason: $out"

module two
add two a FuzzOne ''
add two b/c FuzzOne ''
expect 0 "listing a tree with targets" list "$work/two"
[ "$out" = "$(printf 'a FuzzOne\nb/c FuzzOne')" ] || fail "listed: $out"
expect 0 "running them" run 1s "$work/two"
[ "$(grep -c '^== ' <<<"$out")" = 2 ] || fail "ran: $out"

# A target the build leaves out passes go test without running.
module hidden
add hidden a FuzzOne '' ''
add hidden a FuzzTagged '' '//go:build never'
expect 1 "a target that does not run" run 1s "$work/hidden"

# A crash fails the run, is kept as an input, and does not stop the others.
module crash
add crash a FuzzBoom 'if len(b) > 2 { t.Fatal("boom") }'
add crash b FuzzFine ''
expect 1 "a crashing target" run 5s "$work/crash"
grep -q '^== FuzzFine in b' <<<"$out" || fail "stopped at the crash: $out"
ls "$work"/crash/a/testdata/fuzz/FuzzBoom/* >/dev/null 2>&1 || fail "the crashing input was not kept"

needed() {
  local want=$1 got
  shift
  got=$(printf '%s\n' "$@" | bash "$script" needed "$work/two")
  [ "$got" = "$want" ] || fail "needed $*: $got, want $want"
}
needed true a/code.go
needed true b/c/testdata/fuzz/FuzzOne/seed
needed true go.mod
needed true go.sum
needed true scripts/ci/fuzz.sh
needed true .github/workflows/fuzz.yml
needed true README.md a/code.go
needed false README.md b/other.go ab/code.go
needed false ''

[ "$failed" = 0 ] && echo "ok: fuzz"
exit "$failed"
