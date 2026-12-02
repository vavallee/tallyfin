#!/usr/bin/env bash
# Tests for the layering and forbidden-construct rules in .golangci.yml.
#
# scripts/ci/testdata/lint is a throwaway module laid out like this repository.
# Every line that must produce a finding carries `// want "<linter>"`. The test
# runs golangci-lint with the repository's config over that module and
# requires the findings to be exactly the marked lines: one per violation, and
# none anywhere else (the allowed package paths).
set -euo pipefail

repo="$(cd "$(dirname "$0")/../.." && pwd)"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cp -R "$repo/scripts/ci/testdata/lint/." "$work/"
cp "$repo/.golangci.yml" "$work/.golangci.yml"
cd "$work"

want=$(grep -rn --include='*.go' '// want "' . \
  | sed -E 's#^\./([^:]+):([0-9]+):.*// want "([a-z]+)".*#\1:\2:\3#' | sort)

got=$(golangci-lint run --config .golangci.yml --enable-only depguard,forbidigo \
    --issues-exit-code 0 --max-issues-per-linter 0 --max-same-issues 0 --show-stats=false \
    --output.text.path stderr --output.json.path stdout ./... 2>/dev/null \
  | jq -r '.Issues[] | "\(.Pos.Filename):\(.Pos.Line):\(.FromLinter)"' | sort)

if [ "$got" != "$want" ]; then
  echo "FAIL: lint findings differ from the // want markers"
  comm -23 <(echo "$want") <(echo "$got") | sed 's/^/  missing:    /'
  comm -13 <(echo "$want") <(echo "$got") | sed 's/^/  unexpected: /'
  exit 1
fi
echo "ok: $(wc -l <<<"$want") findings, each on a marked line, none elsewhere"
