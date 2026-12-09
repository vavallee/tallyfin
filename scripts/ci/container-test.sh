#!/usr/bin/env bash
# Boots compose.example.yaml with a built image and checks what the running
# container may do (docs/ROADMAP.md M0.19). Needs docker compose, curl and
# openssl.
#
# Usage: container-test.sh <image> [port]
set -euo pipefail

image=${1:?usage: container-test.sh <image> [port]}
port=${2:-58080}
cd "$(dirname "$0")/../.."

work=$(mktemp -d)
export TALLYFIN_IMAGE=$image TALLYFIN_PORT=$port TALLYFIN_SECRETS_DIR=$work/secrets
compose() { docker compose -p tallyfin-container-test -f compose.example.yaml "$@"; }
cleanup() {
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $*"
  compose logs --tail 50 || true
  exit 1
}

# A shell beside the service, in its process namespace and as its user: the
# image has none. /proc/1/root is the service's own view of the filesystem.
beside() {
  docker run --rm --pid "container:$container" --user "$uid:$uid" --cap-drop ALL --network none \
    --entrypoint sh "$probe" -c "$1" 2>&1
}

ready() {
  for _ in $(seq 1 60); do
    [ "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/readyz")" = 200 ] && return 0
    sleep 1
  done
  return 1
}

boot() {
  uid=$1
  compose down --volumes >/dev/null 2>&1 || true
  TALLYFIN_UID=$uid TALLYFIN_GID=$uid compose up --detach --no-build --quiet-pull
  ready || fail "/readyz did not answer 200 as UID $uid"
  container=$(compose ps --quiet tallyfin)
}

check_process() {
  local status got
  status=$(beside 'cat /proc/1/status')
  got=$(awk '/^Uid:/ {print $2, $3, $4, $5}' <<<"$status")
  [ "$got" = "$uid $uid $uid $uid" ] || fail "UIDs of the process: $got, want $uid"
  for set in CapInh CapPrm CapEff CapBnd CapAmb; do
    got=$(awk -v s="$set:" '$1 == s {print $2}' <<<"$status")
    [ "$got" = 0000000000000000 ] || fail "$set is $got"
  done
  grep -q '^NoNewPrivs:[[:space:]]*1' <<<"$status" || fail "the process may gain privileges"
}

check_filesystem() {
  local path got
  beside 'touch /proc/1/root/var/lib/tallyfin/probe' >/dev/null || fail "the volume is not writable"
  # /tmp is writable by anyone, so only a read-only filesystem refuses it.
  for path in /probe /tmp/probe /etc/probe /var/lib/probe; do
    if got=$(beside "touch /proc/1/root$path"); then
      fail "$path is writable"
    fi
    grep -q 'Read-only file system' <<<"$got" || fail "$path: $got"
  done
}

check_web_app() {
  curl -s "http://127.0.0.1:$port/" | grep -q '<div id="root">' || fail "/ is not the web app"
}

check_healthcheck() {
  compose exec -T tallyfin /tallyfin healthcheck || fail "healthcheck fails on a working service"
  compose stop postgres >/dev/null 2>&1
  if compose exec -T tallyfin /tallyfin healthcheck >/dev/null 2>&1; then
    fail "healthcheck passes with the database down"
  fi
}

# The image must not depend on the Compose file to leave root.
user=$(docker image inspect --format '{{.Config.User}}' "$image")
case ${user%%:*} in
  '' | 0 | root) fail "the image runs as '$user'" ;;
esac
docker image inspect --format '{{json .Config.Healthcheck.Test}}' "$image" | grep -q healthcheck ||
  fail "the image has no HEALTHCHECK"

probe=$(sed -n 's/^[[:space:]]*image:[[:space:]]*\(postgres:[^[:space:]]*\)$/\1/p' compose.example.yaml)
scripts/compose-secrets.sh "$TALLYFIN_SECRETS_DIR"

for as in 65532 12345; do
  boot "$as"
  check_process
  check_filesystem
  echo "ok: UID $as"
done
check_web_app
check_healthcheck
echo "ok: container"
