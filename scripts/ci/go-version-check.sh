#!/usr/bin/env bash
# Fails when a workflow or a Dockerfile uses a Go other than go.mod's
# toolchain directive, or when a setup-go step pins no version at all (it would
# then install whatever the runner image ships).
#
# Usage: go-version-check.sh [repository root]
set -euo pipefail

root=${1:-.}
cd "$root"

want=$(sed -n 's/^toolchain go//p' go.mod)
if [ -z "$want" ]; then
  echo "go.mod has no toolchain directive"
  exit 1
fi

bad=0
report() {
  echo "$1"
  bad=1
}

check_dockerfile() {
  local file=$1 tag
  while IFS= read -r tag; do
    [ "${tag%%-*}" = "$want" ] || report "$file: golang:$tag, go.mod toolchain is go$want"
  done < <(grep -o 'golang:[^@ ]*' "$file" | sed 's/^golang://')
}

check_workflow() {
  local file=$1 got steps pins
  while IFS= read -r got; do
    [ "$got" = "$want" ] || report "$file: go-version $got, go.mod toolchain is go$want"
  done < <(sed -n 's/^[[:space:]]*go-version:[[:space:]]*"\{0,1\}\([^"[:space:]]*\)"\{0,1\}.*/\1/p' "$file")
  steps=$(grep -cE '^[[:space:]]*(-[[:space:]]*)?uses:[[:space:]]*actions/setup-go@' "$file" || true)
  pins=$(grep -cE '^[[:space:]]*go-version:' "$file" || true)
  [ "$steps" = "$pins" ] || report "$file: $steps setup-go steps but $pins go-version pins"
}

dockerfiles=0
while IFS= read -r file; do
  dockerfiles=$((dockerfiles + 1))
  check_dockerfile "$file"
done < <(find . \( -name node_modules -o -name vendor -o -name .git \) -prune \
  -o -type f \( -name 'Dockerfile*' -o -name '*.Dockerfile' \) -print | sed 's|^\./||')

workflows=0
for file in .github/workflows/*.yml .github/workflows/*.yaml; do
  [ -f "$file" ] || continue
  workflows=$((workflows + 1))
  check_workflow "$file"
done

if [ "$bad" = 1 ]; then
  echo "Bump go.mod, every Dockerfile golang tag and every setup-go go-version together."
  exit 1
fi
echo "Go $want everywhere: go.mod, $dockerfiles Dockerfiles, $workflows workflows"
