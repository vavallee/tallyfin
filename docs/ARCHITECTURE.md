# Tallyfin architecture

How Tallyfin is built. What it builds is in [SCOPE.md](SCOPE.md); what it defends
against is in [THREAT_MODEL.md](THREAT_MODEL.md). Rule numbers `L1`–`L19` refer
to SCOPE.md section 5. Bindery requirement numbers (`B1`–`B51`) refer to the
lessons from bindery, the author's previous Go service, listed in section 9.

## 1. Shape

One Go binary, `tallyfin`, plus one PostgreSQL database. The React web app is
built at release time and embedded in the binary. There is no Redis, message
broker or time-series extension.

Subcommands: `serve`, `migrate`, `healthcheck`, `reset-password`, `rekey`,
`db-check`.

Footprint target: under 256 MB resident memory at rest with three servers
configured (decision 1). The binary runs as a non-root user, needs one writable
directory (image cache, export files) and no other filesystem access.

```mermaid
flowchart LR
  subgraph Clients
    B[Browser]
    T[API clients with tokens]
    P[Reverse proxy]
  end
  subgraph tallyfin [tallyfin serve]
    IN[Inbound policy: auth, route table, rate limits, audit]
    API[HTTP API and SSE]
    UI[Embedded web app]
    ING[Ingest per server]
    CAT[Catalogue and user sync]
    JOB[Job runner]
    NOT[Notification engine]
    NEW[Newsletter engine]
    QRY[Statistics and history queries]
    IMP[Importers and exporters]
    OUT[Outbound API manager]
  end
  DB[(PostgreSQL)]
  JF[Jellyfin servers]
  NT[Notification targets, SMTP]
  OIDC[OpenID Connect provider]
  B --> P --> IN
  T --> IN
  IN --> API
  IN --> UI
  API --> QRY --> DB
  ING --> DB
  CAT --> DB
  JOB --> DB
  JOB --> NOT
  JOB --> NEW
  JOB --> IMP
  ING --> NOT
  ING --> OUT
  CAT --> OUT
  NOT --> OUT
  NEW --> OUT
  IN --> OUT
  OUT --> JF
  OUT --> NT
  OUT --> OIDC
```

### 1.1 Package layout and dependency direction

Dependencies point inward (CLAUDE.md): domain packages import neither
`net/http` nor SQL drivers.

| Layer | Packages (proposed) | Imports |
|---|---|---|
| Domain | `internal/domain/play` (L1–L19 as pure functions over snapshots), `internal/domain/notify` (conditions, templates), `internal/domain/stats` (bucket arithmetic), `internal/domain/netpolicy` (address policy and URL validator, 2.2), `internal/domain/upstream` (request classification, breaker, 2.4), `internal/domain/authz` (who may call a route, 3.4) | standard library only |
| Ports | interfaces declared next to their domain consumer | domain |
| Adapters | `internal/store` (pgx, SQL), `internal/jellyfin` (typed Jellyfin client), `internal/ingest` (Jellyfin sessions to play-rule inputs, the connection to each server), `internal/outbound` (API manager, outbound), `internal/inbound` (auth, route table, limits), `internal/notify/agents`, `internal/jobs`, `internal/web` | domain, ports |
| Composition | `cmd/tallyfin` | everything; wiring only |

The play rules are a pure function `Apply(state, input, now, settings) →
(state', events)`, where an input is a snapshot of sessions, a lost websocket, an
unreachable server, a restart announcement, a Tallyfin start or an admin's close;
persistence and notification fan-out happen in adapters. Every L-rule test runs against that function without a database.

## 2. API manager, outbound

Every outbound request — Jellyfin HTTP and websocket, notification targets, SMTP,
OpenID Connect discovery and token calls, release checks, geolocation database
downloads — goes through `internal/outbound`. No other package constructs an
`http.Client`, `http.Transport` or `net.Dialer`; a lint rule in CI forbids it
(B19).

### 2.1 Upstream registry

An **upstream** is one remote party with one policy. Each configured Jellyfin
server, each notification agent instance, each OpenID Connect provider and each
fixed service (release check, geolocation database) is an upstream. Callers ask
for an upstream by id; they never pass a URL and a credential separately.

| Field | Meaning | Jellyfin server default | Notification target default |
|---|---|---|---|
| `kind` | `jellyfin`, `notify:<agent>`, `smtp`, `oidc`, `fixed:<name>` | `jellyfin` | per agent |
| `base_url` | scheme, host, port, optional path prefix; no userinfo, query or fragment | operator-typed | operator-typed |
| `address_policy` | which resolved addresses may be dialled (2.2) | `operator-service` | `public`; per-target opt-in `operator-service` |
| `allowed_ports` | per upstream, not global | any | 80, 443, plus the configured port |
| `timeout` | per request, including body read | 15 s | 10 s |
| `body_cap` | maximum response bytes; exceeding is an error, never a truncation | 8 MiB (`/Items` pages) | 64 KiB |
| `message_cap` | maximum bytes of one websocket message; a longer one ends the socket as `TooLarge` | 1 MiB | none (no websocket) |
| `concurrency` | in-flight requests | 4 | 2 |
| `rate` | requests per interval, token bucket | 10/s, burst 10 | 1/s, burst 5 |
| `quota` | optional daily request cap | none | per agent (e.g. provider limits) |
| `retry` | which outcomes retry, attempts, backoff | 3 attempts, 500 ms–8 s jittered | 5 attempts over 1 h (delivery job) |
| `breaker` | consecutive-failure threshold and open interval | 5 failures, 30 s → 5 min | 5 failures, 1 min → 30 min |
| `redirects` | `none` or `same-origin`, hop cap | `none` | `same-origin`, 3 hops |
| `credential` | reference to an encrypted secret and how to inject it | `Authorization: MediaBrowser … Token=` | per agent (header, bot token in path, SMTP auth) |
| `tls` | minimum TLS 1.2; optional CA bundle per upstream; never skip verification | system roots | system roots |
| `user_agent` | fixed | `tallyfin/<version> (+<project URL>)`, operator-overridable contact (B1) | same |

Rows live in PostgreSQL (`upstream`), editable through the API; defaults come
from the kind. Changing a policy takes effect on the next request.

### 2.2 Address policy

| Policy | Allowed destinations | Used for |
|---|---|---|
| `operator-service` | public, RFC 1918 private, carrier-grade NAT, loopback, unique-local IPv6 | URLs the admin typed for infrastructure: Jellyfin, self-hosted ntfy/Gotify, SMTP relay, OpenID Connect issuer |
| `public` | public unicast only | webhooks and hosted notification services by default |

Always refused, in every policy: link-local (`169.254.0.0/16`, `fe80::/10`),
cloud metadata addresses, `0.0.0.0/8`, multicast, reserved, documentation
ranges, IPv4-mapped forms of refused addresses, NAT64 (`64:ff9b::/96`,
`64:ff9b:1::/48`), 6to4 (`2002::/16`), Teredo (`2001::/32`), IPv4-compatible
(`::/96`), zone identifiers, non-TCP networks and non-HTTP(S) schemes.

Validation happens at save time and again at every TCP connect: the dialer
resolves once, checks every answer and dials the checked literal address
(defence against DNS rebinding, B2). Redirects, where allowed, are re-validated
per hop, pinned to the original host, and never replay a request body on
307/308 (B50). `Authorization`, `Cookie`, `X-Api-Key` and `Referer` are never
sent across hosts. Every write path for a URL — create, update, import,
settings restore, test-by-id — calls the same validator (B30).

URLs found inside upstream responses are never fetched. Images are fetched by
Tallyfin-built paths (`/Items/{id}/Images/{type}?tag=`) under the configured
server base URL only.

### 2.3 Request pipeline

Order inside `outbound.Do(ctx, upstreamID, request)`:

1. **Not configured** check: missing upstream or credential returns
   `NotConfigured` without a network call (B25).
2. **Breaker** open: returns `Unavailable` immediately.
3. **Shared hold**: a hold set by an earlier refusal applies to every caller of
   that upstream; if the hold outlasts the caller's deadline, `Held` is returned
   at once (B3).
4. **Quota** ticket taken immediately before sending; cache hits and connection
   tests are free (rule from bindery incident 12).
5. **Concurrency** slot, then **rate** token (both required, B22).
6. **Credential injection** from the encrypted store; callers never see it.
7. **Send** through the guarded transport with the upstream's timeout and an
   overall deadline inherited from the caller (B26).
8. **Read the body** up to `body_cap`, then **classify** (B23). Success is
   recorded only after the body is read and parsed.
9. **Retry** only `RateLimited`, `Unavailable` (502, 503, 504) and transport
   errors, with jittered exponential backoff, `Retry-After` honoured up to 60 s,
   never sleeping past the caller's deadline (B4). A method other than GET or
   HEAD is retried only after a 429, which says nothing was done.
10. **Record**: metrics, health state, breaker counters, hold. Redact before
    anything is logged or stored (B7, B49).

A websocket is opened with `outbound.Dial`: steps 1 to 7 apply to the
handshake, which is attempted once and classified and recorded like a request.
The concurrency slot and timeout end with the handshake. What happens on the open
socket is not recorded; ingest decides when to dial again.

Connection tests (`Probe`) skip holds, caches and quota but still obey address
policy and redaction (B9).

### 2.4 Typed outcomes

Callers branch on the type, never on message text (B5).

| Outcome | Produced when | Effect |
|---|---|---|
| `OK` | 2xx with a valid body | resets breaker |
| `NotModified` | 304 on a conditional request (B46) | cache entry reused |
| `NotConfigured` | no upstream or credential | no request sent |
| `Held` | a hold outlasts the caller's deadline or one minute, or the caller gave up waiting for a slot | no request sent |
| `CredentialRejected` | 401; 403 on an endpoint the credential must reach | upstream health `credential_rejected`; one notification (`on_tokenexpired`); no retry |
| `NotFound` | 404 for a resource | returned to caller; never interpreted as "the server has no sessions" |
| `RateLimited` | 429; 503 with `Retry-After`; `RateLimit-*` headers at zero; 200 with a provider-specific rate-limit body | hold with cause |
| `QuotaExhausted` | the upstream's daily quota, or Tallyfin's own `quota` cap | hold until reset; Tallyfin's own cap is labelled as such (bindery incident 12) |
| `Unavailable` | 502, 503, 504, connect refused, TLS failure, timeout | retry, breaker count |
| `ServerUpgrading` | Jellyfin serves its startup/migration page instead of the API (non-JSON answer from `/System/Info/Public` while the server is reachable) | ingest pauses, plays stay open (L8) |
| `TooLarge` | body exceeds cap | no retry |
| `Refused` | address policy violation | no request sent; audit event |
| `Invalid` | 4xx other than the above, or an unparseable body | no retry; sanitised first line kept for connection tests only (B8) |

"Upstream did not answer" is never stored as "upstream has no such record"
(B24): a failed Jellyfin call never closes a play, deletes a user or marks an
item removed.

### 2.5 Health, breaker, holds and metrics

- `upstream_state` (separate from the user-edited `upstream` row, B29): last
  outcome, last success, last failure, hold-until and cause, breaker state,
  quota counters. Holds and quota counters survive restarts; when keyed by a
  credential they use an HMAC of it, not a plain hash (B28).
- One breaker implementation for all upstreams (B45): closed → open after N
  consecutive `Unavailable`; half-open after the open interval with one probe.
- Enabled upstreams are never disabled automatically; health is shown and one
  notification is sent on entering a failure state (B10).
- Prometheus metrics per upstream (B44): `tallyfin_upstream_requests_total{upstream,kind,outcome}`,
  `tallyfin_upstream_request_duration_seconds{upstream,kind}`,
  `tallyfin_upstream_retries_total`, `tallyfin_upstream_hold_active`,
  `tallyfin_upstream_breaker_state`, `tallyfin_upstream_quota_remaining`.
  Upstream labels are ids, never URLs.

### 2.6 Redaction and credentials

- One list of secret names (query parameters, headers, JSON keys:
  `api_key`, `apikey`, `token`, `access_token`, `password`, `secret`, `Token=` in
  `Authorization: MediaBrowser`, and others) and path patterns for webhook URLs
  with embedded secrets (Discord, Slack, Telegram bot paths). Applied to log
  fields, stored error text and transport errors (Go's `*url.Error` embeds the
  URL) at the client boundary (B7, B49).
- Credentials are encrypted at rest with AES-256-GCM under an operator-supplied
  keyring (key id in each ciphertext; additional authenticated data binds the
  secret to its upstream id and type, or to its setting key). `rekey` rotates offline (B47).
- Every secret can come from an environment variable or a `_FILE` path (B47).
- The API is write-only for secrets: responses carry `configured: true`; an
  empty value on update keeps the stored secret; an explicit clear removes it
  (B7).

### 2.7 Jellyfin client and credential

`internal/jellyfin` is a typed client over the API manager. It sends only
`Authorization: MediaBrowser Client="tallyfin", Device="tallyfin",
DeviceId="<install id>", Version="<version>", Token="<key>"` on HTTP and on the
websocket handshake; never `?api_key=` or `?ApiKey=` (the key would reach
Jellyfin and proxy access logs). The install id is a random UUID made by the
migrations (`installation`). The key is write-only in the server API, goes only
to the address it was entered with, and has to be entered again to change that
address. It tolerates version differences listed in
SCOPE.md section 2 (removed `NowPlayingQueueFullItems`, new `TranscodeReasons`
values) and preserves unknown enum values instead of failing.
`HardwareAccelerationType` members are lower case in the source at v10.10.7,
v10.11.11 and v12.0; a known member is accepted in any casing all the same. An
answer that is not the expected shape is `Invalid`, never an empty result.

The websocket uses `github.com/coder/websocket` (ISC licence, compatible with
GPL-3.0), which a lint rule limits to `internal/outbound` and test code. The
client sends `KeepAlive` every 30 s and gives the socket up after 75 s without
any message.

**Jellyfin credential (P2, proposed).** An API key created in Jellyfin's
dashboard. Facts: Jellyfin has no scoped or read-only credential (JF
`src/Jellyfin.Database/Jellyfin.Database.Implementations/Entities/Security/ApiKey.cs`
has no scope or expiry fields); an API key gets the Administrator role (JF
`Jellyfin.Api/Auth/CustomAuthenticationHandler.cs`) and "Api keys are
unrestricted" (JF `DefaultAuthorizationHandler.cs`). A non-admin user token sees
only its own sessions, so it cannot monitor. Between the two full-admin options,
an API key is not tied to a device row, is not subject to `MaxActiveSessions`,
does not expire on a password change, and can subscribe to `Sessions` on 10.11+.
Its cost: it receives no user-routed websocket messages (`LibraryChanged`,
`UserDataChanged`), which Tallyfin replaces with polling (section 5).

### 2.8 Calls Tallyfin makes to Jellyfin

| Purpose | Call | Frequency |
|---|---|---|
| Identity, version, reachability | `GET /System/Info/Public` | on connect, every reconnect attempt |
| Server details | `GET /System/Info` | on connect |
| Thresholds | `GET /System/Configuration` | on connect, each catalogue sync |
| LAN subnets | `GET /System/Configuration/network` | on connect, each catalogue sync |
| Live sessions | websocket `SessionsStart` `"0,<sessions_interval>"`; `GET /Sessions?activeWithinSeconds=960` | push; reconcile every 60 s |
| Users | `GET /Users` | 12 h, on connect, manual |
| Libraries | `GET /Library/VirtualFolders` | 12 h, on connect, manual |
| Catalogue | `GET /Items?parentId=<library>&recursive=true&includeItemTypes=…&fields=…&sortBy=DateCreated&sortOrder=Ascending&startIndex&limit=200&enableTotalRecordCount=false&minDateLastSaved=`; next page at `startIndex+190`, so that deletions during a pass move no item past both pages; end at an empty page | per library; incremental hourly, full weekly, paced |
| Recently added | `GET /Items?parentId=<library>&sortBy=DateCreated&sortOrder=Descending&limit=50` | 5 min |
| Activity log (sign-in audit, backfill) | `GET /System/ActivityLog/Entries?minDate=` | on `ActivityLogEntry` signal (an empty message) or 5 min |
| Library of a playing item | `GET /Items/{id}/Ancestors?userId=`, the `CollectionFolder` | per item, cached |
| Media segments (later) | `GET /MediaSegments/{itemId}` | per item, cached |
| Images | `GET /Items/{id}/Images/{type}?tag=&maxWidth=` with `If-Modified-Since` (no `ETag` is sent) | on demand, cached |
| Stop, message | `POST /Sessions/{id}/Playing/Stop`, `POST /Sessions/{id}/Message` | admin action |
| Sign-in on behalf of a user | Quick Connect endpoints; `POST /Users/AuthenticateByName`; then `POST /Sessions/Logout` with the returned token | user action |

## 3. API manager, inbound

### 3.1 Middleware order

Fixed, tested as a whole (B15): request id → route metrics and debug request
line → trusted-proxy resolution (B14) →
Host allowlist (B34) → panic recovery to a problem document → security headers
→ body cap (default 64 KiB, per-route override) → content-type enforcement →
address rate limit → authentication → route policy (role, scope, data scope) →
caller rate limit → CSRF → handler with deadline → audit.

- Forwarded headers (`X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host`,
  the proxy identity header) are removed unless the TCP peer is in
  `trusted_proxies`. The resolved client address and the fact "arrived through a
  trusted proxy" are kept as two separate fields (legacy defect: overwriting
  `RemoteAddr` lost the second).
- The Host allowlist applies while requests can succeed without a credential
  the browser must hold (setup and proxy-header modes), to every route except
  `/healthz` and `/readyz`; a refusal is 421. Addresses are allowed only when
  listed, like names.
- Handler deadline 20 s, shorter than the server write timeout (30 s) (B26).
- Errors are RFC 9457 problem documents with a stable `code` and the request id;
  database, filesystem and upstream error text is never returned (B15). A row
  the caller may not see answers 404.

### 3.2 Authentication methods

Each method can be disabled; disabled methods are hidden from the sign-in page.

| Method | Mechanism | Notes |
|---|---|---|
| Local password | argon2id (m=64 MiB, t=3, p=2), rehash on parameter change, at most 4 concurrent hashes, dummy hash for unknown accounts | |
| Session cookie | 32 random bytes; only the HMAC is stored; idle 12 h, absolute 7 d; `__Host-` prefix, `Secure`, `HttpOnly`, `SameSite=Lax`; revoked on logout, password change, role change, admin action | A plain-http public URL gets `tallyfin_session` without the prefix and `Secure`, with a startup warning. A session is created only while the password it was earned with is current (`identity.password_version`). |
| OpenID Connect | authorisation code with PKCE, `state` and `nonce`; discovery and token calls through the outbound manager (`operator-service` policy); ID token signature, issuer, audience and expiry checked | Identity = (issuer, subject). Role from a configured group claim mapping. Automatic account creation optional, as role `user` with no linked Jellyfin user. |
| Trusted proxy header | configured header (e.g. `Remote-User`) accepted only when the TCP peer is in `trusted_proxies`; optional groups header | Identity = (proxy, header value). |
| Jellyfin credential | Quick Connect (no password passes through Tallyfin) or `AuthenticateByName`; Tallyfin rate-limits per account and address before forwarding; the returned Jellyfin token is logged out at once | Identity = (server SystemId, Jellyfin user id). Jellyfin has no per-IP limit and its per-user lockout disables the account permanently (JF `UserManager.cs:676-700`), so Tallyfin's limiter protects Jellyfin accounts too. |
| API token | `Authorization: Bearer tfy_<id>_<secret>`; never in a query string | 3.3 |

One function, `authz.Decide(principal, route)`, answers every access question;
the middleware and `/api/v1/me` use it (B33). A verified-credential flag in the
request context (cookie versus token) drives CSRF: cookie-authenticated unsafe
methods need the CSRF header; token requests do not (B13). The header is
`X-CSRF-Token`, an HMAC of the session token. Unsafe requests without a verified
token, including setup and sign-in, are also refused when `Sec-Fetch-Site`, or
failing that `Origin`, shows another site.

Until the owner account exists, a route answers only if it is marked
`DuringSetup`; others return 409 `setup_required`.

### 3.3 Tokens

| Property | Rule |
|---|---|
| Owner | an account; a token never exceeds its owner's current role and data scope, and never counts as the instance owner. It can be given only scopes the role can use when it is made. At most 50 unrevoked per account |
| Name | required, unique per account |
| Format | `tfy_` prefix (detectable by secret scanners), public id, 32 random bytes |
| Storage | HMAC-SHA256 of the secret under a dedicated key (key id stored); the plaintext is shown once at creation |
| Scopes | closed set: `activity:read`, `history:read`, `stats:read`, `catalogue:read`, `users:read`, `history:write`, `sessions:control`, `notifications:read`, `notifications:write`, `newsletters:write`, `exports:write`, `imports:write`, `settings:read`, `settings:write`, `servers:write`, `audit:read`, `metrics:read` |
| Expiry | optional; default 90 days; non-expiring tokens need an explicit choice |
| Last used | time and address, written at most once per minute |
| Revocation | individual; revocation is checked on every request (legacy defect: revoked tokens still authenticated). `reset-password` revokes all of an account's tokens; a password change by the user does not |
| Minting | only from a cookie-authenticated session, never with a token |

### 3.4 Route table

Every route is declared once:

```go
inbound.Route{Method: "POST", Path: "/api/v1/activity/{id}/stop",
      Scope: "sessions:control", Data: authz.AllData,
      BodyCap: 4 << 10, Audit: "play.stop_requested", Handle: stopPlay}
```

| Field | Meaning |
|---|---|
| `Roles` | Roles besides `admin` that may call the route. Empty means `admin` only. |
| `Scope` | The scope a token needs. `authz.AnyToken` accepts any valid token; empty refuses every token. |
| `Data` | `authz.NoData`, `authz.OwnData` (rows filtered to the caller's linked users) or `authz.AllData`. Required unless the route is unauthenticated. |

`Self` marks a change to the caller's own account: a `viewer` may make it and no
token may. `Limit` counts calls per account (password change) and `AddressLimit` per
client address (sign-in, setup); the classes of 3.5 apply to every route
without being declared. Building the
router fails on a declaration that cannot be enforced as written: an unknown
role, scope or data scope; `viewer` on a method other than GET; `user` on
`AllData`; roles or a scope on an unauthenticated route.

Authentication, authorisation, deadline and audit are built into each route's
own handler, so what is enforced is the declaration of the route that was
dispatched to. A refused request does not reach the audit hook. Lint forbids
importing the router library outside `internal/inbound` and registering on
`net/http`'s multiplexer.

The router is built from this table; enforcement is derived from the
declaration, not added separately (legacy design: declaration and enforcement
were separate and could drift). Unauthenticated routes are an explicit
method-and-path list in `internal/domain/authz` (B12). Lower roles are allow-listed: a new route is closed
to `user` and `viewer` until listed.

Tests: (a) walk the chi router and assert every registered route is in the table
and every table row is registered; (b) a security matrix of route × principal
(anonymous, `user`, `viewer`, `admin`, token with each scope, token of a demoted
owner, revoked token) asserting allow or deny; (c) the OpenAPI document is
compared with the table both ways (B42).

Roles: `admin` (everything), `viewer` (read everything, change nothing), `user`
(own data only: the Jellyfin users linked to the account, and libraries those
users can access per `Policy.EnabledFolders`). Data scope is enforced in the
store layer, in SQL, before `LIMIT` (B31). The first account is the owner, an
`admin` that other admins cannot demote.

### 3.5 Rate limits

Token buckets keyed by (class, key), 429 with `Retry-After`, bounded memory
failing closed (B16, B41).

| Class | Key | Default |
|---|---|---|
| sign-in | address (IPv6 /64) and account, both | 10 per 15 min |
| setup | address | 5 per hour |
| password change | account | 5 per hour |
| read | token or account, and address | 20/s, burst 60 |
| write | token or account | 5/s, burst 20 |
| export, import | account | 2 concurrent |

Before authentication, every route that needs a credential is also counted by
address at the read rate, so refused credentials stop reaching the database.
The account key of sign-in is the normalised username, existing or not, and is
counted in the handler because the name is in the body. Each table holds 10 000
keys, drops only buckets that are full again, and refuses new keys while there
is no room. The export and import class arrives with the first such route (M5).

Limiters are in memory and per replica; baseline runs one replica (section 6.3).

### 3.6 Audit log

Append-only table, no update or delete grant for the application role;
retention-based purge only (default 1 year). The application purges and cuts
addresses through `audit_purge` and `audit_forget_addresses`, which run as the
schema owner and refuse entries younger than 29 and 6 days.

Events: sign-in success and failure (method, account if known, address), sign-out,
session revocation, token creation, use from a new address, revocation; account
and role changes; Jellyfin user links; server add, change, delete, credential
change; upstream policy changes and address-policy refusals; settings changes
(key names, never secret values); history deletion, purge, restore; stream stop
and message requests; exports and imports; privacy setting changes (exclusions,
anonymisation, retention). Each row: time, actor (account, token id, method),
address, action, target, outcome, request id.

`internal/audit` writes the rows. A route declares its action and the router
records the call after the handler, with its outcome; the handler names the
account and target where the credential does not. A call refused before the
handler (no credential, role, rate limit, CSRF) is not recorded. A row is
written after the action, not in its transaction: a failed write is logged and
the action stands. A token's address is "new" when it differs from the address
last recorded for it, which is updated at most once a minute. No row holds a
name that was typed or a setting's value. `GET /api/v1/audit` (`admin`,
`viewer`, scope `audit:read`) pages newest first.

### 3.7 Live updates and CORS

Server-Sent Events at `/api/v1/events`, authenticated like any route, with
authorisation re-checked per event against the subscriber's data scope and a
periodic re-validation of the session.

`internal/live` holds the broker. Each event gets a position (a start-up epoch
and a sequence number), which is the SSE `id`; the broker keeps the last 1024
events and a subscriber holds up to 256 unread. A publisher never waits: a
subscriber whose buffer is full is ended, and its client reconnects with
`Last-Event-ID`. A position from another epoch, from the future or older than
what is kept gets a `resync` event instead. Each subscription has a filter
(for the `user` role, the plays of the account's linked Jellyfin users, read
from `account_jellyfin_user`) applied to every event, to the replay as well, and
replaced on each re-validation, which authenticates the original request again,
so a revoked session or token, a demotion and a change of links apply to a
stream already open. A route declared `Stream` has no handler deadline and
extends the write deadline for each write.

The workers of `internal/ingest` publish: `play.opened`, `play.closed`, a
`play.updated` for a rejoin, a stream change or a watched threshold at once and
for other movement at most once per `activity.refresh_seconds`, and
`play.stop_requested` / `play.stop_ignored` around a stop. The activity list
reads the open plays each worker publishes in its `view`; a stop and a close run
as commands on the worker's own goroutine, so they never race with an input.
Both therefore see only the servers this process holds the lease of (6.3). CORS: explicit allowlist of origins,
empty by default (B43). `/metrics` requires a token with `metrics:read` or a
configured network allowlist (B51). The allowlist grants nothing to a relayed
request whose client is unknown, or under a `Host` that is neither an address
nor a configured name.

## 4. Data model

Entities and key relationships. Column lists are indicative; the first
migration is designed from this section.

### 4.1 Servers, upstreams, identities

| Entity | Key fields | Relationships |
|---|---|---|
| `server` | id, name, server_name, `jellyfin_system_id` (unique), version, deep_link_url, thresholds snapshot, network subnets snapshot, plaintext-to-public warning | one `upstream`, which holds the base URL; a new address or key makes a new one |
| `upstream` | id, kind, base_url, policy fields (2.1), credential_id | 0..1 `server`; 0..1 `notification_agent` |
| `upstream_state` | upstream_id, outcome, hold, breaker, quota counters | 1:1 `upstream` |
| `credential` | id, type, key_id, ciphertext | referenced by `upstream` |
| `jellyfin_user` | id, server_id, jellyfin_user_id, name, is_admin, disabled, avatar tag, keep_history, archived, deleted, friendly_name; unique (server_id, jellyfin_user_id) | many plays |
| `person` | id, display name | links `jellyfin_user` rows across servers for combined statistics |
| `account` | id, role, display name, disabled, preferences (time zone, formats) | many `identity`, `session`, `api_token`; many linked `jellyfin_user` (data scope) |
| `identity` | account_id, provider (`local`, `oidc:<issuer>`, `proxy`, `jellyfin:<system id>`), subject, password_hash (local only); unique (provider, subject) | |
| `session` | token HMAC, account_id, created, last seen, idle/absolute expiry, revoked | |
| `api_token` | public id, HMAC, key_id, account_id, name, scopes, expires_at, last_used_at, last_used_address, revoked_at | |
| `audit_event` | section 3.6 | |

### 4.2 Catalogue

| Entity | Key fields | Relationships |
|---|---|---|
| `library` | server_id, jellyfin item id, name, collection_type, keep_history, archived, excluded, deleted | many items |
| `media_item` | server_id, jellyfin_item_id, kind, name, original title, series/season/album/artist references, index numbers, runtime, year, `provider_ids`, path (admin-only), date_created, last_seen_at, removed_at, superseded_by | self-references for hierarchy and re-link |
| `media_source` | media_item_id, jellyfin source id, container, size, bitrate | many `media_stream` |
| `media_stream` | media_source_id, index, type, codec, profile, language, channels, layout, bitrate, width, height, frame rate, bit depth, range type, spatial format, forced, default, external | |

Plays reference `media_item` and also store a title snapshot, so history stays
readable after an item is removed. Re-link (SCOPE.md 3.6) sets
`superseded_by` and repoints plays in one transaction.

A removed item with history matches a present one of the same kind, series and
episode numbers when they share a provider id naming the item itself and
conflict in none; without provider ids, when file name, title and series name
are the same. Among several, those with the same file name are preferred. One
match is applied, after a run that read all of the server's libraries; several
are listed by `GET /api/v1/catalogue/ambiguous-matches`. An open play is moved
once closed.

### 4.3 Plays

| Entity | Key fields | Relationships |
|---|---|---|
| `play` | uuid; server_id; jellyfin_session_id; jellyfin_user_id; media_item_id plus title snapshot; media_source_id; class (L2); client, client_version, device_name, device_id, device_type; remote_address (`inet`), network_class; started_at, stopped_at, last_observed_at, last_checkin_at; play_ms, paused_ms, unobserved_ms, pause_count; start/final/max position ticks; runtime ticks; watched, percent, watched_rule (mode and thresholds used); initial_play_method; state (`open`, `closed`); end_reason (L8); counted (L10); group_id (L12); initial (L14); live channel and program; source (`live`, `import:<kind>`) | many `play_stream`, `stream_change`, `play_participant` |
| `play_stream` | play_id, kind (`video`, `audio`, `subtitle`), segment ordinal, valid_from, valid_to; **source**: stream index, codec, profile, level, language, title, channels, layout, bitrate, width, height, frame rate, bit depth, range type, spatial format, forced, external, default; **delivered**: decision (`direct_play`, `copy`, `transcode`, `burn_in`, `external`, `none`), codec, bitrate, width, height, channels, container; transcode reasons; server HW setting; derivation flags | |
| `stream_change` | play_id, at, position, changed fields (before, after), cause (`play_method`, `audio_track`, `subtitle_track`, `media_source`, `transcode`, `rejoin`) | |
| `play_participant` | play_id, jellyfin_user_id | `AdditionalUsers` (L17) |
| `raw_payload` | id, server_id, received_at, source (`ws`, `poll`, `import`), message type, session id, play_id, Jellyfin's JSON document (`jsonb`), payload hash | many-to-one `play` |
| `ingest_state` | server_id, the state of the play rules as JSON (`internal/ingest.Saved`: open, held and rejoinable plays, recent stops, the last document of each open play), updated_at | one per server; written in the transaction that writes the plays |
| `ingest_connection` | server_id, occurred_at, status (the states of 5.1 except `connecting`), outcome of the failure that led there | many per server; purged with the audit log |

Raw payload retention: the per-session JSON document exactly as Jellyfin sent it,
minus `Capabilities.DeviceProfile` (bulky, no analytic value), any field on
the secret list, any string that looks like a link or a header with a secret in
it, `NowPlayingQueue`, `NowPlayingQueueFullItems` and `NowViewingItem` (they name
items other than the one played, which may be in an excluded library), the
excluded users among `AdditionalUsers`, and `RemoteEndPoint` when addresses are
not stored; stored when the session's projection changes plus the first and
last snapshot of each play; deduplicated by hash; default retention 30 days.
Purpose: re-derive new columns for recent plays after a schema change and debug
accounting (the legacy design stored a normalised copy, which could not be
re-derived). Excluded users and libraries are filtered before storage.

IP history per user is a query over `play` (and, for sign-ins, `audit_event`),
not a separate table, so retention applies in one place.

### 4.4 Notifications, newsletters, exports

| Entity | Key fields | Relationships |
|---|---|---|
| `notification_agent` | id, agent type, name, upstream_id, non-secret config | many rules |
| `notification_rule` | agent_id, triggers, conditions (parsed tree stored as JSON), condition logic, subject/body templates per trigger, user and library filters, enabled | |
| `notification_event` | id, trigger, server_id, play_id or item id, occurred_at, parameter snapshot | many deliveries |
| `notification_delivery` | event_id, rule_id, status (`queued`, `sent`, `failed`, `suppressed`), attempts, next_attempt_at, outcome type, rendered subject and body (retention 30 days) | backed by a job |
| `recently_added_pending` | server_id, item id, first_seen, group key | flushed after the delay |
| `newsletter` | id, type, schedule (cron), time frame, libraries, template options, delivery (agent or SMTP), recipients, hosted id, auth mode, password hash | many issues |
| `newsletter_issue` | newsletter_id, period, rendered HTML, public uuid, status, sent_at | |
| `export` | id, account_id, scope, format, status, file path, expires_at | |
| `import_run` | id, kind, status, counts, errors (redacted) | |
| `setting` | key (from an allowlist), value | B32 |
| `setting_secret` | key (from the same allowlist), key id, ciphertext bound to the key | secret settings; refused to the read-only role |
| `job`, `schedule` | section 6 | |

## 5. Ingestion

### 5.1 Server connection state machine

```mermaid
stateDiagram-v2
  [*] --> Connecting
  Connecting --> Subscribed: handshake ok, SessionsStart sent, GET /Sessions ok
  Connecting --> Backoff: Unavailable
  Connecting --> CredentialRejected: 401
  Connecting --> Upgrading: ServerUpgrading
  Subscribed --> Degraded: websocket lost
  Degraded --> Subscribed: reconnected, GET /Sessions ok
  Degraded --> Down: reconcile polls failing
  Down --> Connecting: retry timer
  Backoff --> Connecting: jittered 1 s to 60 s
  Upgrading --> Connecting: /System/Info/Public answers normally
  CredentialRejected --> Connecting: credential changed by admin
  Subscribed --> Restarting: ServerRestarting or ServerShuttingDown
  Restarting --> Connecting
```

| State | Ingest behaviour | Plays |
|---|---|---|
| `Subscribed` | snapshots from websocket; reconcile poll every 60 s; `KeepAlive` every 30 s | normal (L1–L19) |
| `Degraded` | reconcile poll only, same 60 s interval; reconnect with backoff | continuity kept while polls succeed (L1) |
| `Down`, `Backoff` | no snapshots | stay open; closed after `server_down_close_after` (L8); `on_intdown` after 60 s |
| `Upgrading` | probe `/System/Info/Public` every 30 s | as `Down`, but `on_intdown` is labelled "upgrading". Only this call tells it apart: other calls answer 503, with `Retry-After` (read as rate limiting) or without (unavailable), and the websocket may be accepted |
| `Restarting` | — | all open plays closed at message time (L8) |
| `CredentialRejected` | no requests until the credential changes | as `Down`; `on_tokenexpired` once |

The poll interval never drops below 30 s in any state; there is no fast-poll
fallback (decision 3).

### 5.2 Single writer per server

Each server has one ingest goroutine holding a PostgreSQL advisory lock keyed by
the server id (not one lock for all servers, as in the legacy design). The lock
belongs to a connection of its own, outside the pool, and that connection also
makes the goroutine's writes: a process that lost the connection has lost the
lock and can no longer write. Each process lists the servers every 10 s and
takes the ones no other holds. Snapshots
are applied in order: `domain/play.Apply` produces the new state and events; the
adapter writes play rows, stream segments, stream changes and raw payloads in one
transaction (notification events are enqueued from M4). Open plays are ordinary
rows (`state='open'`), and the whole state of the rules is written beside them
in `ingest_state`, so a crash loses nothing (legacy defect: an unlogged table
was emptied by a crash). A process that starts reads the state and applies
`TallyfinStarted`: a play whose session is still shown goes on, with the time
between counted as unobserved; one whose session is gone ends as
`tallyfin_restart`.

Each connection state of 5.1 is derived from the facts the worker holds (a
stream is open, the last poll worked, a server answered once, a restart was
announced, an upgrade was seen, the credential was refused), not set by
transitions, so that no combination of faults leaves it in a state the table
does not name. After a failed call to a server that is up, `Ping` reads
`/System/Info/Public` past holds and the breaker: only it tells an upgrading
server from one that refuses.

### 5.3 Tests

- Pure tests for each L-rule from scripted snapshot timelines.
- A fake Jellyfin (HTTP and websocket) driven by scripted timelines, with fault
  injection (drops, 401, 503, oversize bodies, redirects to a refused address,
  startup page), and fixtures for 10.11 and 12.x.
- Recorded fixtures from real servers, scrubbed by an allowlist redactor, for
  client behaviours the rules depend on (L13). `internal/testfake/fixture` holds
  the redactor, the recorder and the scanner, which share one table: a field not
  in it is dropped on recording and fails the build if committed. The scanner
  runs with the tests over every `testdata/jellyfin` directory. It cannot tell a
  person's name in a field kept as server vocabulary, such as `Client`, so a new
  recording is still read before it is committed.
- Nightly runs against real Jellyfin containers of each supported version (B11),
  and on pull requests that change what they test: `test/integration/jellyfin`
  and `.github/workflows/integration.yml`. The same tests write the recordings in
  `internal/jellyfin/testdata`.
- Fuzz targets: snapshot decoder, condition parser, template renderer, URL
  validator, importers.

## 6. Jobs

### 6.1 Job table with leases

| Column | Purpose |
|---|---|
| kind, dedupe_key | unique while `queued` or `running` (partial unique index) |
| payload | JSON, no secrets |
| status | `queued`, `running`, `done`, `failed`, `dead` |
| run_after, attempts, max_attempts, backoff | per-kind retry policy |
| lease_owner, lease_until | claim sets `lease_until = now + lease`; the worker extends it while running |
| last_error | redacted, typed outcome |

Claim with `FOR UPDATE SKIP LOCKED`. A reaper returns rows whose lease expired to
`queued` with `attempts + 1` (legacy defect: a killed job blocked its kind
forever). A run cancelled by
shutdown is queued again without using an attempt; one that loses its lease is
cancelled. Per-kind concurrency and timeout. Schedules (`schedule` table) store
`last_run` and `next_run` in the database, not in memory.

Bulk jobs (catalogue sync, imports, newsletter rendering, regroup) have a per-run
wait budget and a consecutive-failure breaker designed with the upstream hold
(B27), and use paced fan-out: concurrency cap plus minimum interval between
starts (B6).

### 6.2 Scheduled jobs

| Job | Default |
|---|---|
| Catalogue incremental sync per server | hourly; full weekly |
| Users and libraries sync | 12 h |
| Recently-added detection and flush | 5 min; flush after 300 s delay |
| Activity-log poll | 5 min or on signal |
| Notification delivery | on event |
| Newsletter issue | per newsletter cron |
| Retention: raw payloads, IP truncation, audit purge, history age limit, finished jobs; notification bodies and expired exports when they exist | daily |
| Image cache purge | daily |
| Upstream health probe for held or open-breaker upstreams | per breaker interval |

### 6.3 Process lifecycle

Startup: load config, open the pool, run migrations if enabled, start jobs,
start ingest, start HTTP. Shutdown: stop accepting HTTP, drain in-flight
requests, stop ingest (close websocket cleanly), drain the job group, then close
the pool (B37; legacy defect: shutdown was not awaited). One active replica is
the supported topology; per-server advisory locks and job leases already allow a
second replica to take over, but rate limiters and the SSE broker are per
replica.

### 6.4 Database

PostgreSQL 16 or later. Migration runner: embedded files, one transaction per
migration including the ledger row, checksum ledger, refusal of duplicate or
out-of-order numbers, refusal to start when the database is ahead of the binary,
scoped post-checks, and offline `db-check` (B36). Single database role with
migrate-on-start by default; an optional three-role profile (owner, app,
read-only) for the Helm chart, under which the app role has no `UPDATE` or
`DELETE` on `audit_event`.

## 7. Carried from legacy and rewritten

From the review of the retired legacy implementation. "Carry" means the code
moves with its tests and with the listed defects fixed in the same commit that
introduces it.

| Area | Verdict | Changes required |
|---|---|---|
| `safehttp` (pinned dialer, deny list, body cap, `Classify`) | carry with changes | add 6to4, Teredo, `64:ff9b:1::/48`, IPv4-compatible prefixes; per-upstream ports (the global deny list blocked SMTP); becomes the bottom layer of `internal/outbound` |
| Second outbound path in the importer (bare `http.Client` sending the Jellyfin key) | rewrite | goes through the API manager |
| `jellyfin` client | carry with changes | `Authorization: MediaBrowser` header; no `api_key` in the websocket URL; one request helper; typed errors; status classification fixed (legacy matched a prefix that never occurred, so 401 and 500 were recorded as unreachable) |
| `auth` (argon2id, sessions) | carry as is | |
| `authz` | carry with changes | scopes and auth method on the principal |
| Rate limiter | carry with changes | keys for token, account, route; proxy hop count |
| Route table, roles | carry with changes | scope field; enforcement derived from the declaration |
| Authentication handlers, tokens | carry with changes | revocation checked; username normalised at lookup; password-change limit; `last_used_at` throttled; no minting by token; SQL moved out of handlers |
| Setup, audit, `reset-password` | carry as is | setup token no longer logged at WARN in plaintext (printed once to the console only) |
| Identity model | rewrite | `identity(provider, subject)` table for OIDC, proxy and Jellyfin sign-in; sign-in method separated from data scope |
| `ingest` transition logic, single write path, normalizer property test | carry with changes | millisecond accounting; stop-event id pairing fixed; season/episode 0 kept; raw Jellyfin payloads stored; per-stream segments and stream-change events; per-server lock |
| Playback schema, migrations 001–009 | rewrite | one new `001` designed from section 4 |
| Migration runner | carry with changes | ordering and ahead-of-binary checks; fixed lock key |
| Role split | carry with changes, opt-in | single role default; three-role profile for the chart |
| `problem`, `respond`, `params`, `patch` | carry with changes | one generic cursor, one list envelope |
| Middleware | carry with changes | compression, general rate limit, route metrics; CSP without `style-src 'unsafe-inline'` |
| SSE | carry with changes | data race fixed; `Last-Event-ID` resume; per-event authorisation |
| OpenAPI contract and security-matrix harness | carry the mechanism, restart the content | add token and scope dimensions |
| `jobs` | carry with changes | leases, reaper, dedupe key, persistent schedules, per-kind policy |
| `importer` (streaming parsers, idempotent ids) | carry with changes | runs as a job; through the API manager; remapped to the new schema; sample data synthetic only |
| `analytics` (bucket arithmetic, daylight-saving tests) | carry with changes | re-targeted to `play`; hour, weekday, client, resolution, codec dimensions |
| `search` | carry with changes | |
| `metrics` | carry with changes | route and per-upstream metrics |
| `config` | carry with changes | `_FILE` for every secret including the database URL |
| `crypto/secretbox` | carry with changes | keyring with key ids; drop the legacy open path |
| `redact`, `csvsafe`, `lang`, `webui` | carry as is | redact gains webhook-path patterns |
| `notify`, `newsletter` | rewrite | legacy were stubs |
| `cmd/tallyfin serve` | rewrite | per-upstream wiring; awaited shutdown |
| `testdb` | carry with changes | no caller-based role exemption |
| `testfake/jellyfin` | carry with changes | scripted timelines, users, sign-in, items, newer versions |
| `testseed` | rewrite | |
| `testtime`, coverage gate, fixture scanner | carry as is | fuzz script must fail when no targets exist |
| Web app: tooling, API client, shell, components, stylesheet | carry | pages rebuilt; light theme; type-aware lint; contract-generated mocks |
| Dockerfiles, release workflow, Helm chart templates | carry with changes | generic values; standard `Ingress`; no root init container; digest-pinned images |

Nothing environment-specific from the legacy repository (hostnames, addresses,
cluster or storage names, personal identifiers, fixture time zones) is copied;
fixtures are synthetic and use RFC 5737 / RFC 3849 addresses.

## 8. Deployment

| Form | Contents |
|---|---|
| Docker Compose | `tallyfin` and `postgres` services; secrets via `_FILE`; health checks that reflect database state; configurable UID/GID |
| All-in-one image | `tallyfin` and PostgreSQL in one container for small installs, data in one volume |
| Helm chart | deployment, service, standard `Ingress`, optional NetworkPolicy, backup CronJob (`pg_dump`), external or bundled PostgreSQL |
| Binary | static, `CGO_ENABLED=0`, linux/amd64, linux/arm64 (plus others the toolchain builds), systemd unit example |

Images are multi-arch (amd64, arm64), non-root, digest-pinned bases, signed, with
an SBOM.

## 9. Bindery requirements adopted

All 51 requirements from the bindery review are adopted. Requirement text is
abbreviated.

| # | Requirement | Where in Tallyfin |
|---|---|---|
| B1 | One User-Agent source, per-install contact | `outbound` (2.1) |
| B2 | Address policy tiers by who supplied the URL; checked at save and at connect; per-hop redirect checks | `outbound` (2.2) |
| B3 | Per-upstream hold shared by all callers, with cause; fail fast past deadline | `outbound` (2.3) |
| B4 | Retry only 429/502/503/504/transport; jitter; clamped `Retry-After`; respect deadline | `outbound` (2.3) |
| B5 | Typed outcomes | `outbound` (2.4) |
| B6 | Bounded, paced fan-out; scheduled work in staggered batches | `jobs` (6.1) |
| B7 | One secret-name list; write-only credentials | `redact`, settings API (2.6) |
| B8 | Upstream error bodies never relayed except sanitised first line on tests | `outbound` (2.4) |
| B9 | Connection tests skip holds and caches | `outbound` (2.3) |
| B10 | Health per upstream; one notification; never auto-disable | `upstream_state` (2.5) |
| B11 | Nightly live canaries | CI against real Jellyfin versions (5.3) |
| B12 | Explicit unauthenticated list; route helpers; router-enumerating test; allow-listed lower roles | route table (3.4) |
| B13 | Verified-credential flag drives CSRF; token in header; no query-string credential | `inbound` (3.2) |
| B14 | Forwarded headers stripped unless trusted peer | middleware (3.1) |
| B15 | Fixed middleware order; body cap; one error shape; 404 for hidden rows | middleware (3.1) |
| B16 | Login limiter with atomic acquire, bounded memory, hash concurrency cap | rate limits (3.5), auth (3.2) |
| B17 | First-run setup as one conditional insert, JSON only | setup |
| B18 | Session secret minimum length failing closed; server-side revocation; key rotation | auth keyring (3.2, 2.6) |
| B19 | Single outbound constructor enforced by a lint rule that runs in CI | `outbound`, CI (2) |
| B20 | Upstream registry with per-upstream policy | `upstream` (2.1) |
| B21 | One rate-limit implementation | `outbound` limiter |
| B22 | Concurrency cap and rate both required | `upstream` fields (2.1) |
| B23 | Recognise every refusal form in one place; read body before success | classifier (2.3, 2.4) |
| B24 | "Did not answer" never stored as "no such record"; failed poll never closes a play | `outbound` (2.4), L8 |
| B25 | "Not configured" checked in the shared layer | `outbound` (2.3) |
| B26 | Overall deadline per user operation shorter than write timeout | middleware (3.1), `outbound` (2.3) |
| B27 | Bulk jobs: wait budget and failure breaker designed with the hold | `jobs` (6.1) |
| B28 | Persist holds and quotas; key by keyed hash | `upstream_state` (2.5) |
| B29 | Health writes never touch user-edited columns | `upstream_state` separate table (2.5) |
| B30 | Every door that writes a URL runs the same validation | `outbound` validator (2.2) |
| B31 | Ownership and data scope in the store layer from the first migration, on by default | store layer (3.4) |
| B32 | Settings read by allowlist | `setting` (4.4) |
| B33 | One function answers "has admin rights" | `authz.Decide` (3.2) |
| B34 | Host-header allowlist for credential-less access modes | middleware (3.1) |
| B35 | Required security checks fail the build | CI |
| B36 | Migration runner: transaction per migration, duplicate refusal, scoped checks, offline check | database (6.4) |
| B37 | Job group drained after HTTP stops and before the pool closes | lifecycle (6.3) |
| B38 | Toolchain version checked across files; `latest` only on releases; licence check | CI, release |
| B39 | Named, hashed, scoped, expiring, revocable tokens shown once | tokens (3.3) |
| B40 | Audit log | audit (3.6) |
| B41 | General inbound rate limit per token and address | rate limits (3.5) |
| B42 | OpenAPI checked against the router; contract tests | route table tests (3.4) |
| B43 | Explicit CORS policy | 3.7 |
| B44 | Per-upstream Prometheus metrics | 2.5 |
| B45 | One circuit breaker | 2.5 |
| B46 | Conditional requests where supported | images with `If-None-Match` (2.8) |
| B47 | Credentials encrypted at rest; secrets from env or files | 2.6 |
| B48 | Uniform response-size cap on every outbound client | `body_cap` (2.1) |
| B49 | Redaction of free-text secrets in logs and stored errors | 2.6 |
| B50 | Redirect hops pinned; no body replay on 307/308 | 2.2 |
| B51 | `/metrics` authenticated or network-restricted by default | 3.7 |
