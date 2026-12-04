#!/usr/bin/env bash
# Tests for integration-needed.sh.
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/integration-needed.sh"
failed=0

check() {
  local want=$1 got
  shift
  got=$(printf '%s\n' "$@" | bash "$script")
  if [ "$got" != "$want" ]; then
    echo "FAIL: $* -> $got, want $want"
    failed=1
  fi
}

check true internal/jellyfin/client.go
check true internal/jellyfin/testdata/jellyfin/12.4.0/get-users.200.json
check true internal/ingest/writer.go
check true internal/domain/play/apply.go
check true internal/domain/upstream/policy.go
check true internal/domain/netpolicy/netpolicy.go
check true internal/outbound/socket.go
check true internal/testfake/fixture/rules.go
check true test/integration/jellyfin/10.11/Dockerfile
check true scripts/ci/jellyfin-up.sh
check true scripts/ci/jellyfin-upgrade.sh
check true .github/workflows/integration.yml
check true go.mod
check true README.md internal/outbound/client.go
check false README.md
check false docs/ARCHITECTURE.md internal/web/me.go
check false internal/jellyfinish/x.go
check false ''

[ "$failed" = 0 ] && echo "ok: integration-needed"
exit "$failed"
