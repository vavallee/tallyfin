# Tallyfin threat model

What Tallyfin protects, from whom, and the controls that must exist before the
first feature merges. Scope is in [SCOPE.md](SCOPE.md), design in
[ARCHITECTURE.md](ARCHITECTURE.md). Control ids (`C1`…) are referenced from
code reviews and tests.

## 1. Starting facts

- **Tallyfin holds a Jellyfin administrator credential.** Jellyfin has no scoped
  or read-only credential: the `ApiKey` entity has only `Id`, `DateCreated`,
  `DateLastActivity`, `Name`, `AccessToken` (JF
  `src/Jellyfin.Database/Jellyfin.Database.Implementations/Entities/Security/ApiKey.cs`);
  an API key is given the Administrator role (JF
  `Jellyfin.Api/Auth/CustomAuthenticationHandler.cs`) and skips remote-access
  and parental-schedule checks (JF `DefaultAuthorizationHandler.cs`, "Api keys
  are unrestricted"). A non-admin token sees only its own sessions and cannot
  monitor. **A Tallyfin compromise that reaches the credential is a full Jellyfin
  compromise:** create and delete users, change policies, read other keys and
  device tokens, delete media, install plugins, shut the server down.
- **Tallyfin holds personal data:** who watched what and when, from which device
  and IP address, for every user of every connected server, including people who
  never use Tallyfin.
- **Content shown by Tallyfin is partly attacker-controlled:** media titles and
  tags come from files, device names from clients, usernames from Jellyfin
  admins. All of it is rendered in the web app, notifications and newsletters.
- **Jellyfin itself has no API rate limiting** (no limiter middleware in JF
  `Jellyfin.Server/Startup.cs`) and its brute-force protection is a per-user
  counter that disables the account permanently, with no per-IP limit and no
  timed unlock (JF `Jellyfin.Server.Implementations/Users/UserManager.cs:676-700`).

## 2. Assets

| Id | Asset | Why it matters |
|---|---|---|
| A1 | Jellyfin credentials (one per server) | Full administrative control of each Jellyfin server (section 1). |
| A2 | Viewing history | Reveals habits, schedules, tastes and household composition. |
| A3 | Client IP addresses, device names, device ids | Personal data; locates people; identifies devices. |
| A4 | Tallyfin authentication material: password hashes, session tokens, API tokens, OIDC client secret, HMAC and encryption keys | Leads to A1–A3 and to A5. |
| A5 | Notification and SMTP secrets: webhook URLs with embedded tokens, bot tokens, SMTP passwords | Lets an attacker post as the operator to their channels. |
| A6 | Jellyfin user passwords during Jellyfin-credential sign-in | Transit through Tallyfin when Quick Connect is not used. |
| A7 | Newsletter recipient addresses | Personal data. |
| A8 | Audit log integrity | Needed to investigate any of the above. |
| A9 | Availability and performance of each Jellyfin server | Tallyfin must not degrade the service it observes (Jellystat's one-second poll exhausted Jellyfin's thread pool, Jellystat#298, #328; jellyfin#13377). |
| A10 | Tallyfin availability and data integrity | Accurate history is the product. |

## 3. Trust boundaries

| Id | Boundary | Crossing |
|---|---|---|
| TB1 | Browser ↔ Tallyfin HTTP | sign-in, cookies, API calls, SSE |
| TB2 | API client ↔ Tallyfin | bearer tokens |
| TB3 | Reverse proxy ↔ Tallyfin | forwarded headers, identity header |
| TB4 | Tallyfin ↔ Jellyfin (HTTP, websocket) | admin credential out; session data, metadata, images in |
| TB5 | Tallyfin ↔ other upstreams (notification targets, SMTP, OIDC provider, release and geolocation sources) | secrets out; responses in |
| TB6 | Tallyfin ↔ PostgreSQL | all stored data |
| TB7 | Host and operator ↔ Tallyfin | environment, secret files, image, volumes |
| TB8 | Jellyfin-sourced content → Tallyfin renderers | titles, tags, device names, usernames into HTML, email, chat messages |
| TB9 | Uploaded import files → Tallyfin parsers | Playback Reporting, Jellystat backups, settings imports |
| TB10 | Public pages (hosted newsletter, optional public summary) | unauthenticated readers |

## 4. Threat actors

| Id | Actor | Capability |
|---|---|---|
| TA1 | Anonymous internet attacker | reaches Tallyfin's HTTP port, possibly through the proxy |
| TA2 | Signed-in `user` (a Jellyfin user with a Tallyfin account) | authenticated, self scope; wants other people's history |
| TA3 | Jellyfin user without Tallyfin access | controls device names, client names, sometimes media metadata |
| TA4 | Malicious or compromised upstream (notification endpoint, OIDC provider, a hostile "Jellyfin" URL) | returns crafted responses, redirects, huge bodies |
| TA5 | Network attacker on a path Tallyfin uses | observes or alters plaintext traffic |
| TA6 | Tallyfin admin (trusted) | full Tallyfin control; must still not gain code execution or the plaintext Jellyfin credential through Tallyfin |
| TA7 | Supply-chain attacker | compromised dependency, base image or CI action |
| TA8 | Holder of a database dump or backup | offline access to TB6 data |
| TA9 | Cross-site attacker | a web page visited by a signed-in admin |

## 5. Threats per boundary

STRIDE: Spoofing, Tampering, Repudiation, Information disclosure, Denial of
service, Elevation of privilege.

### TB1, TB2, TB3 — inbound HTTP

| STRIDE | Threat | Controls |
|---|---|---|
| S | Credential stuffing and brute force on local, Jellyfin-credential and setup sign-in; locking out Jellyfin accounts through Tallyfin | C8, C9 |
| S | Forged `X-Forwarded-For` or identity header bypasses limits or signs in as anyone (bindery incidents 26, 39) | C10 |
| S | Session fixation or theft; long-lived bearer leaks via URLs | C7, C11 |
| S | Race to create the first owner on a fresh install; cross-site form creating it (bindery incident 40) | C12 |
| S | DNS rebinding against the setup page or proxy-header mode | C10 (Host allowlist) |
| T | CSRF on state-changing endpoints (Tautulli GHSA-f72w-9gq8-623r, GHSA-v622-pmjj-gpx3) | C13 |
| R | Admin actions and sign-ins without a trace | C16 |
| I | `user` reads other users' history through a filter, list, export, SSE event or statistic (Streamystats#33) | C5, C6 |
| I | Settings or agent endpoints return secrets (Tautulli `get_settings` returns the API key and password hash) | C17 |
| I | Error messages leak SQL, paths or upstream bodies | C14 |
| I | Stored or reflected XSS reads the session or acts as admin (Tautulli: five stored and one reflected XSS advisories) | C15 |
| D | Request floods, huge bodies, expensive statistics queries | C9, C14, C18 |
| E | A route registered without its role check (bindery incident 32, at least eight times) | C5 |
| E | A token with read scope performs writes; a revoked token still works (legacy defect) | C6 |
| E | Open redirect after sign-in (Tautulli GHSA-7c9r-fhj9-87xm) | C11 |

### TB4 — Jellyfin

| STRIDE | Threat | Controls |
|---|---|---|
| I | The Jellyfin credential appears in logs, URLs, error text, API responses, raw payloads or backups | C1, C2, C3, C17 |
| I | SSRF: an attacker makes Tallyfin send the credential, or an authenticated request, somewhere else (Streamystats GHSA-gxmp-5699-whxw exposed the Jellyfin admin API through its image proxy; Tautulli GHSA-f6rp-qq52-rqpf) | C4 |
| T | A redirect or DNS change sends the credential to a different host | C4 |
| S | TA5 impersonates Jellyfin on a plaintext path and harvests the credential | C4 (TLS verification, warning on `http://` to non-private addresses) |
| D | Tallyfin overloads Jellyfin (fast polling, unbounded catalogue sync) | C19 |
| D | A hostile server returns huge bodies or endless websocket frames | C4 (body caps, timeouts) |
| T | A transient Jellyfin failure is recorded as "all plays ended" or "item removed", corrupting history | C20 |
| E | Admin-only Jellyfin actions (stop, message) reachable by a `user` | C5 |

### TB5 — other upstreams

| STRIDE | Threat | Controls |
|---|---|---|
| I | A webhook URL pointing at internal services (cloud metadata, the database, Jellyfin) | C4 (`public` policy default, link-local always refused) |
| I | Notification secrets leaked through logs or delivery records | C2, C3 |
| S | A hostile OIDC provider or a manipulated discovery document issues tokens for any identity | C7 (issuer pinned, signatures checked, discovery through C4) |
| D | A slow or failing target ties up workers or retries forever | C19 (per-upstream concurrency, breaker, bounded retries) |
| I | Personal data sent to third parties without the operator's choice (Tautulli: telemetry on by default, plex.tv geolocation, whois) | C22 |

### TB6, TB7, TB8 — storage and operator

| STRIDE | Threat | Controls |
|---|---|---|
| I | TA8 reads credentials from a dump | C1 (encrypted with a key held outside the database) |
| I | TA8 reads history and IPs from a dump | C21 (retention, IP truncation) |
| T | SQL injection (Jellystat GHSA-fj7c-2p5q-g56m, GHSA-gjqm-fhgh-rrgv, GHSA-8p88-j43q-rrp9: SQL injection to command execution; Jellystat#42 login bypass) | C18 |
| T | Audit rows altered by the application | C16 (no update/delete grant in the role profile) |
| E | Admin gains code execution through Tallyfin features (Tautulli: Script agent with `PLEX_TOKEN` in its environment, Mako templates, `eval`, git checkout, path browsing) | C23 |
| I | Secrets in environment visible to child processes | C23 (no child processes) |
| E | Container runs as root or with a writable root filesystem | C24 |
| T | Compromised dependency, image or CI action | C25 |

### TB8 — attacker-controlled content

| STRIDE | Threat | Controls |
|---|---|---|
| E | A device name or media title carries HTML or script into the web app, an email newsletter or a Discord/Telegram message (stored XSS, markup injection) | C15 |
| T | Template injection through titles used in notification text | C15 (templates are data; parameters are values, never re-parsed) |
| I | CSV export opened in a spreadsheet executes a formula from a title | C15 (CSV cells neutralised) |

### TB9 — imports

| STRIDE | Threat | Controls |
|---|---|---|
| T | Path traversal or arbitrary file write from an archive (Tautulli GHSA-8ww5-pp25-3jm8; Jellystat GHSA-6x46-6w9f-ffv6) | C26 |
| D | Decompression bombs, oversize uploads, slow uploads holding workers | C26 |
| T | Import writes unvalidated URLs or settings (bindery incident 21, database-import door) | C4 (same validator on every write path), C17 |

### TB10 — public pages

| STRIDE | Threat | Controls |
|---|---|---|
| I | Hosted newsletter or public summary reveals per-user data | C21 (public summary is aggregate and anonymised only; newsletters contain catalogue data, not viewing data) |
| I | Guessable newsletter URLs | random 128-bit ids; optional password or sign-in |

## 6. Weak points found in comparable projects

| Project | Weak point (evidence) | Tallyfin control |
|---|---|---|
| Tautulli | No password by default gives unauthenticated admin access (GHSA-wf26-fcfp-8c3h) | C12: nothing but setup is served until an owner exists |
| Tautulli | State-changing GET endpoints, CSRF (GHSA-f72w-9gq8-623r); admin credential takeover via `/configUpdate` (GHSA-v622-pmjj-gpx3) | C13: no state change on GET; CSRF token on cookie-authenticated unsafe methods |
| Tautulli | Stored XSS ×5 (GHSA-33vr-q476-8wgg, GHSA-24q3-6g6x-9xh9, GHSA-m47m-7q58-4587, GHSA-r6pg-vqxj-v75j, GHSA-f4j7-pjwc-4jrr), reflected XSS (GHSA-mjvc-6cc2-6ffr) | C15 |
| Tautulli | Path traversal / file write on import (GHSA-8ww5-pp25-3jm8) | C26 |
| Tautulli | Open redirect (GHSA-7c9r-fhj9-87xm) | C11 |
| Tautulli | SSRF in the image proxy (GHSA-f6rp-qq52-rqpf) | C4: image proxy takes ids, never URLs |
| Tautulli | One full-admin API key, accepted in the query string, CSRF skipped for `/api` (TT `plexpy/api2.py:106-119`, `plexpy/webauth.py:285-286`); mobile device tokens are full API credentials | C6: named scoped tokens, header only |
| Tautulli | `get_settings` returns the API key, password hash, newsletter password, Cloudinary secret (TT `plexpy/config.py:229-231`) | C17 |
| Tautulli | Raw SQL over the API; database and config download with the API key | excluded features (SCOPE.md 3.11, 3.10) |
| Tautulli | Script agent, Mako templates, `eval`, git checkout, `browse_path` (admin code execution and file access by design) | C23 |
| Tautulli | JSONP support; GET callable for POST-only commands through `/api/v2` (inferred, TT `api2.py:724-733`) | C13, JSON only |
| Tautulli | Session cookie without `Secure`; JWT also returned in the JSON body (TT `webauth.py:435-447`) | C7 |
| Tautulli | Anonymous analytics on by default; geolocation through plex.tv; whois lookups (Tautulli#2781) | C22 |
| Jellystat | SQL injection to remote code execution (GHSA-fj7c-2p5q-g56m, critical); authenticated SQL injection to OS command execution in purge and backup restore (GHSA-gjqm-fhgh-rrgv, GHSA-8p88-j43q-rrp9, critical); login bypass by SQL injection (#42) | C18 |
| Jellystat | Path traversal in the backups endpoint (GHSA-6x46-6w9f-ffv6) | C26 |
| Jellystat | Password compared as plaintext (#544) | C8 |
| Jellystat | One admin login only (#261); `401` behind forward-auth (#350) | roles and proxy sign-in (ARCHITECTURE.md 3.2) |
| Jellystat | One-second `/Sessions` poll degraded Jellyfin (#298, #328; jellyfin#13377) | C19 |
| Streamystats | Unauthenticated SSRF in the image proxy exposing the Jellyfin admin API (GHSA-gxmp-5699-whxw) | C4 |
| Streamystats | Non-admins could read every user's statistics (#33) | C5, C6 |
| Streamystats | Fixed 5 s poll; high idle CPU (#528, #388) | C19 |
| Playback Reporting plugin | `submit_custom_query` executes arbitrary SQL on a read-write connection | no query endpoint (SCOPE.md 3.11) |
| Playback Reporting plugin | Unauthenticated routes (#23, fixed) | C5 |
| Legacy Tallyfin | Revoked API tokens still authenticated | C6, with a test per credential state |
| Legacy Tallyfin | A second outbound path built a bare `http.Client` and sent the Jellyfin key with no address policy | C4, lint rule |
| Legacy Tallyfin | Jellyfin key placed in the websocket URL (`api_key=`) | C1 |
| Legacy Tallyfin | Zero fuzz targets while the fuzz step passed | C27 |
| Legacy Tallyfin | Status classification never matched, so 401 and 500 were recorded as "unreachable" | ARCHITECTURE.md typed outcomes, C20 |
| Legacy Tallyfin | Login looked up the raw username while accounts were stored normalised; no limit on password change | C8 |
| Legacy Tallyfin | Setup token logged in plaintext at WARN level | C12 |
| Legacy Tallyfin | One HMAC key for sessions, CSRF, tokens and setup, without key ids | C7 (separate keys with ids) |
| Legacy Tallyfin | Test database silently gave two suites the schema-owner role; the login timing test never ran in CI | C27 |
| Legacy Tallyfin | Content Security Policy allowed `style-src 'unsafe-inline'` | C15 |
| Legacy Tallyfin | Graceful shutdown not awaited; open plays in an unlogged table lost on crash | ARCHITECTURE.md 5.2, 6.3; C20 |
| Jellyfin | No API rate limit; per-user lockout disables accounts permanently | C8 limits before forwarding; Quick Connect preferred |
| Jellyfin | Non-admin `/Sessions` reads overwrite the shared `TranscodingInfo.HardwareAccelerationType` with `none` (JF `SessionManager.cs:2165-2176`) | Tallyfin never queries `/Sessions` with a non-admin token; the value is labelled a server setting |

## 7. Controls required before the first feature merges

These exist, with tests, before any parity feature is merged. A pull request that
weakens one needs a change to this file.

| Id | Control | Verified by |
|---|---|---|
| C1 | Jellyfin and upstream credentials encrypted at rest (AES-256-GCM, key ids, operator-held keyring, `_FILE` sources); injected by the API manager; never in URLs, logs, API responses, raw payloads or exports | unit tests; a test that greps captured logs and responses for a canary credential |
| C2 | One redaction list applied at the outbound boundary, to logs and to stored error text, including secrets in webhook URL paths | table tests per pattern |
| C3 | Secrets are write-only in the API (`configured` flag) | contract tests |
| C4 | All outbound traffic through the API manager: per-upstream address policy checked at save and at connect with the dialled literal address; link-local and metadata always refused; redirects off for Jellyfin, pinned elsewhere; body caps; timeouts; TLS verification; no URL from a response is ever fetched; lint rule in CI forbids other HTTP clients | fake upstream with an "attacker" redirect target and rebinding resolver; lint |
| C5 | Route table is the only way to register a route; role, scope and data scope declared per route; router-enumeration test and route × principal matrix | security matrix tests |
| C6 | Tokens: hashed, scoped, expiring, revocable, header only, bounded by the owner's current role; revocation and expiry checked per request | matrix rows for revoked, expired, wrong-scope and demoted-owner tokens |
| C7 | Sessions: random opaque tokens, HMAC stored, idle and absolute expiry, revocation on logout and password or role change; `__Host-`, `Secure`, `HttpOnly`, `SameSite=Lax` (when the public URL is plain http the cookie has neither prefix nor `Secure` and `serve` warns: owner decision, ROADMAP.md section 12); separate keys per purpose with key ids; OIDC with PKCE, `state`, `nonce`, issuer and signature checks | unit and integration tests |
| C8 | Passwords: argon2id, bounded concurrent hashing, dummy hash for unknown users, username normalised before lookup; password change rate-limited; Jellyfin-credential sign-in limited per account and address before forwarding | tests, including timing-test job without `-race` |
| C9 | Inbound rate limits per class, keyed by address (IPv6 /64), account and token; 429 with `Retry-After`; bounded memory failing closed | tests |
| C10 | Forwarded and identity headers honoured only from `trusted_proxies` TCP peers; Host allowlist for setup and proxy-header modes | tests with forged headers from untrusted peers |
| C11 | No credential in a URL anywhere (inbound or outbound); post-sign-in redirect only to same-origin relative paths | tests |
| C12 | First-run setup: only setup is served until an owner exists; owner creation is one conditional insert; JSON content type and same-origin required; setup token printed once to the console, never logged | tests |
| C13 | No state change on GET; CSRF header on cookie-authenticated unsafe methods; exemption driven by the verified-token flag only | matrix tests |
| C14 | Fixed middleware order; body caps; handler deadline; RFC 9457 errors without internal text; panic recovery | tests |
| C15 | Output encoding: React escaping with no raw-HTML rendering of upstream data; strict Content Security Policy without `unsafe-inline`; server-rendered email and newsletter HTML through contextual auto-escaping (`html/template`); chat agents escape per target format (Markdown, HTML); notification templates parsed once, parameters inserted as values; CSV formula neutralisation | tests with hostile titles and device names per renderer |
| C16 | Audit log for authentication, tokens, admin mutations, privacy changes, stream control; append-only for the application role | tests |
| C17 | Settings and agent configuration read by allowlist; imports and restores pass the same validators as the API | tests |
| C18 | SQL only through parameterised queries; dynamic sort and filter fields mapped from a closed set; no raw query endpoint; statement timeout | lint, tests, fuzzing of the search grammar |
| C19 | Load on Jellyfin bounded: websocket first; reconcile poll ≥ 30 s; catalogue sync paced and incremental; per-upstream concurrency and rate; breaker | tests asserting request counts against the fake Jellyfin |
| C20 | A failed or missing upstream answer never closes plays, deletes users or marks items removed; open plays stored durably | L8 tests |
| C21 | Privacy controls (section 8) in the first schema: exclusions filter before storage, retention jobs, IP truncation, data scope in SQL | tests |
| C22 | No outbound call the operator did not configure: no telemetry, no remote news, no lookups; optional features (release check, geolocation download) off by default | tests asserting zero outbound requests on a default install |
| C23 | No code execution features: no child processes, no script agents, no user-supplied server-side templates, no `eval`, no self-update, no filesystem browsing | lint (forbid `os/exec` outside tests) |
| C24 | Image runs as non-root with a read-only root filesystem, one writable volume, no capabilities | container tests in CI |
| C25 | Dependencies and actions pinned; licence check; vulnerability scanning; signed images with SBOM; required checks fail the build | CI |
| C26 | Imports: size caps, streaming parsers, no archive extraction to paths, no filesystem paths accepted from requests, timeouts, run as jobs | fuzz targets, tests |
| C27 | Fuzz targets exist for snapshot decoding, condition parsing, template rendering, URL validation and importers, and the fuzz job fails when none run | CI |

## 8. Privacy controls

Tallyfin records people who did not choose to be recorded. The controls below
are baseline (SCOPE.md section 6, rank 16; FB#1161, 33 votes: "I always feel like
I'm creepily spying on my friends and family").

| Control | Behaviour | Default |
|---|---|---|
| User exclusion ("keep history" off) | Plays of that Jellyfin user are not stored: no play row, no raw payload, no IP. Live activity still shows them to admins unless "hide from activity" is also set. | off per user |
| Library exclusion | Same, per library. | off per library |
| Anonymisation mode | Usernames, device names and IPs replaced by stable pseudonyms in the interface, statistics and exports for all roles except where an admin switches it off. | off |
| IP retention | Full address kept 90 days, then truncated to /24 (IPv4) or /48 (IPv6); "never store" available. (P5) | 90 days |
| Raw payload retention | 30 days. | 30 days |
| Notification body retention | 30 days; delivery status kept. | 30 days |
| History retention | Unlimited by default; configurable age limit. | unlimited |
| Self view | A `user` sees only the plays of the Jellyfin users linked to the account. | baseline |
| Public summary page | Aggregate, anonymised statistics only; no per-user rows. | off |
| Subject export and erasure | Admin can export or erase all data for one Jellyfin user (plays, streams, raw payloads, IPs, participants) in one action, recorded in the audit log. | baseline |
| No third parties | No telemetry; links to TheMovieDB, IMDb and others are built from `ProviderIds` without lookups; geolocation (later) uses a local database only; whois excluded. | enforced (C22) |
| Log hygiene | Secrets always redacted; usernames maskable; IPs in logs only for failed sign-ins (switchable). | as stated |

## 9. Residual risks and assumptions

- A compromise of the running Tallyfin process yields the Jellyfin credential;
  encryption at rest does not help against a live compromise. Mitigation is
  limiting the attack surface (C4, C5, C15, C18, C23). Jellyfin offers nothing
  narrower.
- Admins are trusted with viewing history; privacy controls limit, not prevent,
  what an admin can see.
- Stream termination and messages are client-cooperative; Tallyfin cannot
  guarantee a stream stops.
- LAN/WAN classification and client IPs are only as accurate as Jellyfin's
  `KnownProxies` configuration.
- Rate limiters are per replica; the supported topology is one replica.
- Tallyfin cannot stop a malicious Jellyfin admin from feeding it false session
  data.
