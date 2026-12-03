#!/usr/bin/env sh
# Creates the secret files compose.example.yaml mounts. It never overwrites:
# a new keyring could not decrypt what the old one wrote.
#
# Usage: compose-secrets.sh <directory>
set -eu

dir=${1:?usage: compose-secrets.sh <directory>}
for name in postgres_password database_url keyring session_key; do
  if [ -e "$dir/$name" ]; then
    echo "$dir/$name already exists; nothing was changed" >&2
    exit 1
  fi
done

password=$(openssl rand -hex 32)
key=$(openssl rand -base64 32)
session=$(openssl rand -base64 32)

# The directory keeps other users of this host out. The files are readable by
# all so that the containers' users, which are not yours, can read the mounts.
mkdir -p "$dir"
chmod 700 "$dir"
umask 022
printf '%s\n' "$password" >"$dir/postgres_password"
printf 'postgres://tallyfin:%s@postgres:5432/tallyfin?sslmode=disable\n' "$password" >"$dir/database_url"
printf 'k1:%s\n' "$key" >"$dir/keyring"
printf '%s\n' "$session" >"$dir/session_key"
echo "wrote four secrets to $dir; back up $dir/keyring apart from the database"
