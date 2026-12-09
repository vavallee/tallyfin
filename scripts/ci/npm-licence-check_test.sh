#!/usr/bin/env bash
# The npm licence check passes allowed licences and fails on the others and on
# a package that names none.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# lock <licence field of one package, as JSON members>
lock() {
  printf '{"lockfileVersion":3,"packages":{"":{"name":"app"},"node_modules/a":{"version":"1.0.0","license":"MIT"},"node_modules/b":{"version":"2.0.0"%s}}}' "$1" >"$work/package-lock.json"
}

expect() { # <pass|fail> <name> <licence members>
  lock "$3"
  if node "$root/scripts/ci/npm-licence-check.mjs" "$work/package-lock.json" >"$work/out" 2>&1; then got=pass; else got=fail; fi
  if [[ $got != "$1" ]]; then
    echo "FAIL: $2: wanted $1" >&2
    cat "$work/out" >&2
    exit 1
  fi
}

expect pass "an allowed licence" ',"license":"Apache-2.0"'
expect pass "either of two, one allowed" ',"license":"(GPL-2.0-only OR MIT)"'
expect pass "both of two allowed" ',"license":"MIT AND ISC"'
expect fail "one of two not allowed" ',"license":"MIT AND AGPL-3.0-only"'
expect fail "a licence not on the list" ',"license":"GPL-2.0-only"'
expect fail "no licence" ''
grep -q 'node_modules/b' "$work/out" || { echo "FAIL: the package is not named" >&2; exit 1; }
echo "npm licence check: ok"
