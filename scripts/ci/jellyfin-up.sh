#!/usr/bin/env bash
# Starts a disposable Jellyfin for the integration tests and generates media in
# it. The image is the one pinned for the line, or $JELLYFIN_IMAGE.
#
# Usage: jellyfin-up.sh <line> [port]    (lines: test/integration/jellyfin/*/)
#
# With $TALLYFIN_IT_VOLUMES the data and media are kept in two volumes of that
# prefix, emptied first, so that another version can be started on them.
set -euo pipefail

line=${1:?usage: jellyfin-up.sh <line> [port]}
port=${2:-58096}
here="$(cd "$(dirname "$0")/../.." && pwd)/test/integration/jellyfin"
image=${JELLYFIN_IMAGE:-$(sed -n 's/^FROM //p' "$here/$line/Dockerfile")}
name="tallyfin-it-jellyfin"

docker rm -f "$name" >/dev/null 2>&1 || true
# Published on loopback only: the server is unconfigured until the tests set it up.
volumes=()
if [ -n "${TALLYFIN_IT_VOLUMES:-}" ]; then
  docker volume rm -f "$TALLYFIN_IT_VOLUMES-config" "$TALLYFIN_IT_VOLUMES-media" >/dev/null
  volumes=(-v "$TALLYFIN_IT_VOLUMES-config:/config" -v "$TALLYFIN_IT_VOLUMES-media:/media")
fi
docker run -d --name "$name" -p "127.0.0.1:$port:8096" "${volumes[@]}" "$image" >/dev/null
docker exec -i "$name" sh -s <"$here/media.sh"
echo "$image is at http://127.0.0.1:$port (container $name)"
