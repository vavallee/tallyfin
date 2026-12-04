#!/usr/bin/env bash
# Sets up the oldest supported line, then starts a newer one on its data and
# checks what Tallyfin makes of the server until it is ready (ROADMAP.md V12).
#
# Usage: jellyfin-upgrade.sh <to-line> [port]
set -euo pipefail

to=${1:?usage: jellyfin-upgrade.sh <to-line> [port]}
port=${2:-58096}
cd "$(dirname "$0")/../.."
image=$(sed -n 's/^FROM //p' "test/integration/jellyfin/$to/Dockerfile")
version=$(sed -n 's/.*jellyfin:\([0-9.]*\)@.*/\1/p' <<<"$image")
# The image tag leaves out a zero patch that the server reports.
[[ $version == *.*.* ]] || version=$version.0

export TALLYFIN_IT_VOLUMES=tallyfin-it
scripts/ci/jellyfin-up.sh 10.11 "$port"
docker pull --quiet "$image" >/dev/null
TALLYFIN_IT_URL=http://127.0.0.1:$port TALLYFIN_IT_UPGRADE_TO=$image TALLYFIN_IT_UPGRADE_VERSION=$version \
  go test -tags integration -count=1 -timeout 10m -run 'TestIntegration_V12' -v ./test/integration/jellyfin
