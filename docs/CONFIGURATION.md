# Configuration

Tallyfin reads its configuration from environment variables when it starts
(`internal/config`). It refuses to start if any value is invalid, and reports
every problem in one message. No message contains a secret value.

## Docker Compose

`compose.example.yaml` runs Tallyfin with PostgreSQL. No image is published yet,
so it builds one from the checkout.

```sh
scripts/compose-secrets.sh ./secrets
docker compose -f compose.example.yaml up -d --build
docker compose -f compose.example.yaml logs tallyfin   # holds the setup token
```

The script writes the database password, database URL, keyring and session key.
The directory is readable by you only; the files in it are readable by all, so
that the containers' users can read them once mounted. Back up the keyring apart
from the database.

The `tallyfin` container runs as UID and GID 65532, with a read-only root
filesystem, no capabilities and one writable volume, `/var/lib/tallyfin`.

| Variable (read by Compose) | Default | Meaning |
|---|---|---|
| `TALLYFIN_UID`, `TALLYFIN_GID` | `65532` | User of the `tallyfin` container. Set it before the first start; to change it later, `chown` the volume's contents first. |
| `TALLYFIN_PORT` | `8080` | Port published on `127.0.0.1` |
| `TALLYFIN_PUBLIC_URL` | `http://localhost:8080` | As below; set it with `TALLYFIN_PORT` |
| `TALLYFIN_SECRETS_DIR` | `./secrets` | Where the secret files are |
| `TALLYFIN_IMAGE` | `tallyfin:local` | Image to run, or the name to build |

So that any UID can write a new volume, the image's `/var/lib/tallyfin` has mode
1777. With a bind mount instead of a volume, give the host directory to that UID.

## Secrets from files

Each secret can be set as `NAME` or as `NAME_FILE`, the path of a file holding
it, such as a Kubernetes Secret volume or a Docker secret. The file form keeps
the secret out of the process environment. Setting both is an error. Leading
and trailing whitespace, including the newline `echo` writes, is removed.

## Variables

| Variable | Secret | Default | Rule |
|---|---|---|---|
| `TALLYFIN_DATABASE_URL` | yes | none, required | PostgreSQL connection URL |
| `TALLYFIN_KEYRING` | yes | none, required | `id:base64-key[,id:base64-key…]`. The first key encrypts new values; the others still decrypt older ones. Each key decodes to 32 bytes; ids are 1–32 of `A-Z a-z 0-9 _ -`; ids and keys are unique. |
| `TALLYFIN_SESSION_KEY` | yes | none, required | Base64, decoding to at least 32 bytes; must differ from every keyring key |
| `TALLYFIN_HTTP_ADDR` | no | `:8080` | Listen address, `host:port` or `:port` |
| `TALLYFIN_PUBLIC_URL` | no | `http://localhost:8080` | Absolute `http` or `https` URL that browsers use. With `https`, responses carry `Strict-Transport-Security`. |
| `TALLYFIN_ALLOWED_HOSTS` | no | none | Comma-separated host names or addresses, without scheme or port, answered to besides the public URL's and `localhost`, `127.0.0.1`, `::1` |
| `TALLYFIN_TRUSTED_PROXIES` | no | none | Comma-separated addresses or CIDR prefixes of reverse proxies. A prefix of length zero is refused. |
| `TALLYFIN_MIGRATE_ON_START` | no | `true` | `false` makes `serve` refuse to start while a migration is pending ([three roles](DATABASE.md)) |
| `TALLYFIN_LOG_SIGNIN_ADDRESS` | no | `true` | Whether the line logged for a failed sign-in carries the client address, for tools such as fail2ban |
| `TALLYFIN_API_TOKENS_ENABLED` | no | `true` | `false` refuses every API token and the creation of new ones |
| `TALLYFIN_STORE_ADDRESSES` | no | `true` | `false` stores no client address (see Retention) |
| `TALLYFIN_ADDRESS_RETENTION_DAYS` | no | `90` | Age at which a stored address is cut to /24 (IPv4) or /48 (IPv6); at least 7 |
| `TALLYFIN_RAW_PAYLOAD_RETENTION_DAYS` | no | `30` | How long Jellyfin's raw documents are kept; at least 1 |
| `TALLYFIN_AUDIT_RETENTION_DAYS` | no | `365` | How long audit entries are kept; at least 30 |
| `TALLYFIN_HISTORY_RETENTION_DAYS` | no | `0` | Age at which plays are deleted; `0` keeps all history |
| `TALLYFIN_SYNC_INTERVAL_HOURS` | no | `12` | How often each server's users and libraries are read again, 1 to 168. Also read at start, when a server is added, and on request |
| `TALLYFIN_LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error` (see Logs) |
| `TALLYFIN_LOG_MASK_USERNAMES` | no | `false` | Write `[masked]` for usernames in logs |
| `TALLYFIN_METRICS_ALLOWED_NETWORKS` | no | none | Addresses or CIDRs that may read `/metrics` without a token (see Metrics) |
| `TALLYFIN_CACHE_DIR` | no | `/var/lib/tallyfin/cache` | Absolute path; created if missing; must be writable |
| `TALLYFIN_EXPORT_DIR` | no | `/var/lib/tallyfin/exports` | Absolute path; created if missing; must be writable |

Generate a key with `openssl rand -base64 32`. A keyring with one key:

```sh
TALLYFIN_KEYRING="k1:$(openssl rand -base64 32)"
```

To rotate encryption keys:

1. Put a new key first and keep the old one after it (`k2:<new>,k1:<old>`).
2. Stop the service and run `tallyfin rekey`. It re-encrypts every stored
   secret under the first key in one transaction, or changes nothing.
3. Remove the old key.

`rekey` needs only `TALLYFIN_DATABASE_URL` and `TALLYFIN_KEYRING` (or their
`_FILE` forms).

`TALLYFIN_SESSION_KEY` is a single key. Separate keys for sessions, CSRF, API
tokens and setup are derived from it. Changing it invalidates all of them.

## First run

A new database has no account. While there is none, only `/healthz`, `/readyz`
and `/api/v1/setup` answer, and each start writes a setup token to standard
error (not to the log):

```
setup token: <token>
```

Create the owner account with it. A restart replaces the token. Container
runtimes keep standard error with the container's output, so the token can be
read there until setup is done; it is useless afterwards.

```sh
curl -sS http://localhost:8080/api/v1/setup -H 'Content-Type: application/json' \
  -d '{"setupToken":"<token>","username":"admin","password":"<12 to 256 bytes>"}'
```

Usernames are 3 to 64 characters of `a-z 0-9 . _ -`; capitals and full-width
forms are folded to those.

## Sign-in

`POST /api/v1/auth/sign-in` sets a session cookie and returns a `csrfToken`,
which a client sends as `X-CSRF-Token` with every change it makes. A session
ends after 12 hours without use, and 7 days after it started in any case.
Changing a password ends every session of the account.

When `TALLYFIN_PUBLIC_URL` is `https`, the cookie is `__Host-tallyfin_session`
and `Secure`; sign in over that URL, because browsers do not send it over plain
http. When it is `http`, the cookie is `tallyfin_session` without `Secure`, and
`serve` logs a warning: anyone who can read the network can take a session.

A locked-out account is reset on the server. The password is read from standard
input, the account is enabled, its sessions end and its API tokens are revoked:

```sh
printf '%s\n' "$NEW_PASSWORD" | tallyfin reset-password admin
```

## API tokens

A signed-in account creates tokens for scripts; a token cannot create, list or
revoke tokens. `POST /api/v1/tokens` takes `name`, `scopes` and optionally
`expiresInDays` (1 to 3650, 90 when absent) or `neverExpires`. The answer holds
the token (`tfy_<id>_<secret>`) and no later one does. `GET /api/v1/tokens`
lists them with when and from where each was last used;
`DELETE /api/v1/tokens/{id}` revokes one.

Send a token as `Authorization: Bearer <token>`. A request with a token in its
query string is refused: the URL is already in access logs by then, so revoke
that token. Other `Authorization` headers, such as a reverse proxy's, are
ignored.

An account may give a token the scopes its role can use: `admin` all of them,
`viewer` those ending `:read`, `user` `activity:read`, `history:read`,
`stats:read` and `catalogue:read`. Each request is also limited by the
account's role at that moment. An account has at most 50 tokens that are not
revoked, expired ones included.

Changing your own password does not revoke tokens. Tokens are stored as MACs
under `TALLYFIN_SESSION_KEY`, so changing that key ends them all.

## Host names

Until the owner account exists, a request whose `Host` is not an allowed name is
answered 421 `host_not_allowed`. This stops DNS rebinding, where a web page
points its own domain at your server, from reaching setup. It includes the
server's LAN address: to set up by address, add the address to
`TALLYFIN_ALLOWED_HOSTS` or set it in `TALLYFIN_PUBLIC_URL`. `/healthz` and
`/readyz` answer under any name. Once the owner exists, requests need a session
or token and any name is answered.

## Reverse proxies

`X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host`, `Remote-User` and
`Remote-Groups` are removed unless the connection comes from an address in
`TALLYFIN_TRUSTED_PROXIES`. List only your proxies: any client inside a listed
range can state its own address.

Set it when there is a proxy. Rate limits count client addresses, so without it
everyone behind the proxy shares one allowance, including the ten sign-ins per
15 minutes.

## Rate limits

A refused request is answered 429 with `Retry-After`. The limits are fixed, held
in memory and cleared by a restart.

| What | Counted by | Allowance |
|---|---|---|
| Sign-in | client address, and separately the username tried | 10 per 15 minutes each |
| Setup | client address | 5 per hour |
| Password change | account | 5 per hour |
| Any request that needs a session or token | client address, before it is checked | 20 a second, bursts of 60 |
| `GET` with a session or token | token, or account | 20 a second, bursts of 60 |
| Changes with a session or token | token, or account | 5 a second, bursts of 20 |

An IPv6 address is counted with its whole /64. `/healthz` and `/readyz` are not
limited.

Anyone who can reach the server can use up the sign-in allowance of a username
they know, which keeps its owner from signing in while they keep it up.
Sessions already open and API tokens are not affected. Each table holds 10 000
keys; while one is full, keys it does not hold are refused.

## Audit log

Setup, sign-ins (successful and not), sign-out, password changes and resets,
token creation, revocation and use from a new address are recorded with the
time, account, client address and outcome. `admin` and `viewer` accounts read it
at `GET /api/v1/audit?limit=50`, following `nextCursor` with `&cursor=`.
Requests refused by a rate limit or for lack of permission are not recorded.
Entries are kept for
`TALLYFIN_AUDIT_RETENTION_DAYS`. With the three-role database setup the service
can only remove entries older than 29 days and cut addresses of entries older
than 6.

## Retention

A job applies the retention settings once a day, and once when a new database
is first served. A change to a setting takes effect at its next run.
`GET /api/v1/system/jobs` (`admin`, `viewer`, scope `settings:read`) shows when
it last ran, how that went and when it runs next. Deleted plays cannot be
recovered except from a backup.

With `TALLYFIN_STORE_ADDRESSES=false` no address is written to sessions, tokens
or the audit log, and the job removes those already stored; audit entries keep
theirs until they are 7 days old. It does not change what is logged
(`TALLYFIN_LOG_SIGNIN_ADDRESS`), and rate limits still count addresses in memory.

## Logs

JSON lines on standard output, with credentials replaced. A successful sign-in
logs the username; `TALLYFIN_LOG_MASK_USERNAMES=true` masks it and every other
field that names a user. A name inside a message or an error's text is not
found. `debug` adds one line per request with its route, status and duration.

`PUT /api/v1/system/log` with `{"level":"debug"}` (`admin`, scope
`settings:write`) changes the level without a restart; the next start returns
to `TALLYFIN_LOG_LEVEL`.

## Metrics

`GET /metrics` is in the Prometheus format: requests and their duration by
route, the Go runtime and the process, and what the ingest of each server this
process holds shows (`server` is the server's id):

| Series | Meaning |
|---|---|
| `tallyfin_ingest_connection{server,status}` | 1 for the state of the connection (`subscribed`, `degraded`, `down`, `backoff`, `upgrading`, `restarting`, `credential_rejected`, `connecting`) |
| `tallyfin_streams{server,play_method}` | open plays, by `DirectPlay`, `DirectStream` or `Transcode` |
| `tallyfin_stream_bandwidth_bits_per_second{server,network}` | estimated bandwidth of open plays on `lan`, `wan` and `unknown` networks; nothing measures it, and plays that report no bitrate are left out |
| `tallyfin_streams_without_bitrate{server}` | the plays left out of the bandwidth |

Calls to each upstream are counted in `tallyfin_upstream_requests_total`,
`tallyfin_upstream_request_duration_seconds` and
`tallyfin_upstream_retries_total`. `/metrics` needs a session or a token with `metrics:read` of an `admin` or `viewer`, unless the caller's
address is in `TALLYFIN_METRICS_ALLOWED_NETWORKS`. It answers once the owner
account exists.

The network list grants nothing when:

- a proxy that is not in `TALLYFIN_TRUSTED_PROXIES` forwarded the request, or a
  trusted one did without naming the client;
- the `Host` is a name that is neither the public URL's nor in
  `TALLYFIN_ALLOWED_HOSTS`. An IP address is always accepted. To scrape by a
  service name, list it.

A proxy that adds no forwarding header cannot be told apart from a client: do
not list its address.

```yaml
scrape_configs:
  - job_name: tallyfin
    authorization:
      credentials_file: /etc/prometheus/tallyfin.token
    static_configs:
      - targets: ["tallyfin:8080"]
```

## Settings

`GET /api/v1/settings` (`admin`, `viewer`, scope `settings:read`) lists the
settings kept in the database, and `PATCH` (`admin`, scope `settings:write`)
changes those the body names, all or none. Each arrives with the feature that
reads it; so far:

| Key | Default | Meaning |
|---|---|---|
| `images.cache` | true | Whether pictures fetched from a server are kept in `TALLYFIN_CACHE_DIR/images`. |
| `activity.refresh_seconds` | 5 (1 to 300) | How often a play that only moved on is announced on `/api/v1/events`. A change of stream, a close, a stop request and an ignored stop are announced at once. |

Everything on this page above is set by environment variables.

## Live activity

`GET /api/v1/activity` lists the open plays of every server this process reads
(scope `activity:read`; an account of the `user` role gets those of its linked
Jellyfin users only). No address of a viewer is in the answer, only whether it
is on the local network. `GET /api/v1/events` streams the same as Server-Sent
Events (`text/event-stream`): `play.opened`, `play.updated`, `play.closed`,
`play.stop_requested`, `play.stop_ignored` and `resync`. Each event has an `id`;
a client that reconnects sends it back as `Last-Event-ID` and receives what it
missed (the last 1024 events, only those it may see), or `resync` when that is
no longer possible, which means reading `/api/v1/activity` again. The stream
asks again who it is for every 30 seconds and ends when the session or token is
no longer valid. The history is kept in memory: after a restart every client
gets `resync`. A reverse proxy must not buffer the stream; the response sets
`X-Accel-Buffering: no`.

`POST /api/v1/activity/{id}/stop` (`admin`, or scope `sessions:control`) asks
the client of a play to stop, after showing it `{"message": "..."}` if one is
given (up to 500 characters). Jellyfin answers 204 whether or not the client
obeys, so the answer is `202 {"status": "stop_requested"}`. Within 15 seconds
either the play closes, or `play.stop_ignored` is sent. The call is audited as
`play.stop_requested` with the play as target; the message is not recorded.

`POST /api/v1/maintenance/close-open-plays` with `{"serverId": 1}` (`admin`, or
scope `sessions:control`) closes the open plays of that server with the end
reason `admin` and answers how many. A client that is still playing opens a new
play when it next checks in. It answers 409 for a server this process does not
read.

A secret setting is never returned, only `configured`. Sending `""` keeps the
stored value and `null` removes it; for any other setting `null` restores the
default. Secrets are encrypted under the keyring, and `tallyfin rekey` covers
them. The audit log records which keys changed, not their values.

## Pictures

`GET /api/v1/images/{server}/{item}/{type}?tag=&maxWidth=` (scope
`catalogue:read`) gives an item's picture; `type` is `Primary`, `Backdrop`,
`Thumb`, `Logo`, `Banner` or `Art`. Tallyfin builds the Jellyfin address from
those parts; no address is accepted. The width asked of the server is the next
of 100, 200, 300, 400, 600, 800, 1200 and 1920 at or above `maxWidth` (600
without one). Only PNG, JPEG, GIF and WebP are served. An account of the `user`
role gets the pictures of items its linked Jellyfin users have played, and 404
for others.

A picture named with a `tag` is served from the cache for a day before the
server is asked whether it changed, and one without for five minutes. When the
server cannot be asked, the cached one is served. A daily job removes pictures
unused for 30 days and then the least recently used until the cache holds 512
MiB or less. `POST /api/v1/maintenance/clear-cache?kind=images` (`admin`, scope
`settings:write`) removes all of them.

## Commands that need less

`serve` needs the whole configuration. `healthcheck` reads only
`TALLYFIN_HTTP_ADDR`, and succeeds when `/readyz` on this host answers 200.
`reset-password` needs only `TALLYFIN_DATABASE_URL`.

## Help & Info

The Help & Info page lists every variable. A secret shows only `configured` or
`not set`.
