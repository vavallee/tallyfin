#!/usr/bin/env bash
# The end-to-end test (docs/ROADMAP.md M1.12): bin/tallyfin with the web app in
# it, the fake Jellyfin, and Playwright. Needs TALLYFIN_E2E_DATABASE_URL, an
# empty PostgreSQL database, and a browser for Playwright.
#
# E2E_PLAYWRIGHT overrides the command that runs Playwright, in web/.
set -euo pipefail

: "${TALLYFIN_E2E_DATABASE_URL:?an empty database for the test}"
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

cd "$root"
go build -o "$work/fakejellyfin" ./test/e2e/fakejellyfin
"$work/fakejellyfin" -control 127.0.0.1:58200 -database "$TALLYFIN_E2E_DATABASE_URL" &
pids+=($!)

# Throwaway keys, made for this run.
TALLYFIN_DATABASE_URL=$TALLYFIN_E2E_DATABASE_URL \
  TALLYFIN_KEYRING="k1:$(head -c 32 /dev/urandom | base64)" \
  TALLYFIN_SESSION_KEY="$(head -c 32 /dev/urandom | base64)" \
  TALLYFIN_CACHE_DIR="$work" TALLYFIN_EXPORT_DIR="$work" \
  TALLYFIN_HTTP_ADDR=127.0.0.1:58180 \
  bin/tallyfin serve >"$work/tallyfin.log" 2>&1 &
pids+=($!)

for _ in $(seq 60); do
  curl -fsS -o /dev/null http://127.0.0.1:58180/readyz 2>/dev/null && break
  sleep 1
done
token=$(sed -n 's/^setup token: //p' "$work/tallyfin.log")
if [[ -z $token ]]; then
  echo "no setup token: tallyfin did not start, or the database is not empty" >&2
  tail -20 "$work/tallyfin.log" >&2
  exit 1
fi

cd web
if ! E2E_SETUP_TOKEN=$token ${E2E_PLAYWRIGHT:-npx playwright test}; then
  grep -v 'setup token:' "$work/tallyfin.log" | tail -40 >&2
  exit 1
fi
