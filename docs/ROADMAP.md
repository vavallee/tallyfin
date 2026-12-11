# Tallyfin roadmap to the first parity release

This document plans the work from the first commit of feature code to the first
tagged release, `v0.1.0`, which delivers every row that
[SCOPE.md](SCOPE.md) marks **baseline**. It does not change scope: when this
file and SCOPE.md disagree, SCOPE.md wins and this file is corrected.

Companion documents: [SCOPE.md](SCOPE.md) (what), [ARCHITECTURE.md](ARCHITECTURE.md)
(how), [THREAT_MODEL.md](THREAT_MODEL.md) (controls), [CI.md](CI.md) (gates).

## 1. How to read this document

### 1.1 References

| Prefix | Meaning |
|---|---|
| `S §3.2` | SCOPE.md section 3.2 |
| `L1`–`L19` | session rules, SCOPE.md section 5.3 |
| `P1`–`P5` | owner decisions, SCOPE.md section 1.1 |
| `A §2.3` | ARCHITECTURE.md section 2.3 |
| `B1`–`B51` | bindery requirements, ARCHITECTURE.md section 9 |
| `C1`–`C27` | controls, THREAT_MODEL.md section 7 |
| `V1`–`V13` | Jellyfin behaviours to verify, section 3 of this file |
| `M2.4` | milestone 2, work item 4 |

### 1.2 Work items

Each work item lists what it delivers, the sections it implements, its
acceptance criteria written as tests, its dependencies, its size, and what it
carries from the retired legacy implementation (verdicts from A §7) with the
legacy defects that must be fixed in the same change.

Acceptance criteria name the test that proves them. Under the engineering rules
in [CLAUDE.md](../CLAUDE.md), each of those tests is written first and seen to
fail. Test names are indicative; the behaviour they describe is not.

| Size | Meaning |
|---|---|
| S | up to about three working days; one pull request |
| M | up to about two weeks; one to three pull requests |
| L | more than two weeks; several pull requests, each green on its own |

### 1.3 Rules that apply to every milestone

1. **Vertical milestones.** Each milestone ends with a build that can be deployed
   from source with the Compose example (M0.19) and demonstrated against a real
   Jellyfin server. Nothing is published as a release before M6.
2. **Unverified behaviour gates its rule.** A rule or field that depends on a
   Jellyfin behaviour listed in section 3 as unverified is not implemented until
   the fixture for that behaviour is merged. The dependency is stated on each
   item as "Gated by Vn".
3. **Controls before features.** The THREAT_MODEL.md section 7 controls are
   implemented in M0, with their tests, before the first parity feature (M1)
   merges. Appendix D lists where each control lands; the parts of a
   control that apply to a feature that does not exist yet (for example the
   OpenID Connect checks in C7) land with that feature, in the same pull
   request, and never after it.
4. **Migrations are append-only from the first merge.** M0.3 lands one `001`
   designed from all of A §4 (legacy migrations 001–009 are not carried). Later
   items add numbered migrations; no merged migration is edited (the checksum
   ledger refuses it).
5. **Each new parser lands with its fuzz target** (C27), and each new renderer
   lands with its hostile-content tests (C15), in the same pull request.

## 2. Milestones

| Milestone | Goal | Demonstration at the end | Items | Sizes |
|---|---|---|---|---|
| **M0 Foundation** | Every control a feature relies on: layering, config, database, outbound and inbound API manager, audit, metrics, jobs, Jellyfin client, fixture tooling, container image, CI against real Jellyfin | `docker compose up`; owner setup over the API; sign-in; mint a scoped token; scope and role denials answer RFC 9457 problems; audit rows written; `/metrics` with a token; the integration workflow connects to Jellyfin 10.10.7, 10.11.11, 12.0 and 12.4 with an API key | 20 | 7 S, 7 M, 6 L |
| **M1 Live activity** | Server onboarding, websocket-first ingest with reconcile, play-instance synthesis and the accounting rules, live activity in the first web app | Add a Jellyfin server in the setup wizard; start playback on two clients; the activity page updates over Server-Sent Events with stream details; stop a stream; plays are stored with the L-rule accounting; restart Tallyfin mid-play and the play continues | 12 | 0 S, 8 M, 4 L |
| **M2 History and statistics** | History, home statistics, graphs, users, libraries, item pages, catalogue sync, search, settings and logs pages | Browse history with every filter, open a grouped play, view home cards and all graphs, user and library pages, item info pages, search the catalogue | 10 | 0 S, 4 M, 6 L |
| **M3 Access** | Accounts and roles, OpenID Connect, trusted proxy header, Jellyfin-credential sign-in, `user` data scope, guest views, anonymisation, web interface settings | Sign in through an OpenID Connect provider, through a proxy header and with Quick Connect; a `user` sees only their own plays everywhere; anonymisation hides names; the public summary page shows aggregates only | 7 | 0 S, 4 M, 3 L |
| **M4 Notifications** | Conditions, templates, triggers, delivery through the API manager, nine agents, notification UI | Configure a Discord and an email agent with conditions; play, pause, stop and add media; receive the rendered messages; see the delivery log | 8 | 1 S, 4 M, 3 L |
| **M5 Newsletters, imports and exports** | Recently-added newsletter with hosted view, importers (Jellystat, Playback Reporting, Jellyfin activity log and `UserData`), history exports, subject export and erasure, settings export | Send a newsletter and open its hosted page; import a Jellystat backup and Playback Reporting history; export history as CSV; erase one user's data | 8 | 1 S, 5 M, 2 L |
| **M6 Packaging and release** | Signed multi-arch images, all-in-one image, Helm chart, static binaries, release workflow, upgrade and restore tests, footprint measurement, documentation, release audit | Tag `v0.1.0`; install each of the four forms from the published artifacts on amd64 and arm64 | 10 | 1 S, 7 M, 2 L |

**Totals:** 75 work items (10 S, 39 M, 26 L).

### 2.1 Version of the first release

`v0.1.0`. SCOPE.md defines baseline as "built before the first tagged release",
so the first tag is the parity release and no tag precedes it. The major version
stays 0 because no document commits to a stable REST API or schema yet; a 1.0
needs that commitment written into SCOPE.md first.

### 2.2 Dependencies between milestones

```mermaid
flowchart LR
  M0 --> M1 --> M2
  M1 --> M3
  M2 --> M3
  M1 --> M4
  M2 --> M4
  M2 --> M5
  M4 --> M5
  M3 --> M6
  M4 --> M6
  M5 --> M6
```

M3 and M4 can proceed in parallel once M2's query layer (M2.2, M2.3) exists: M3
needs it to apply data scope, M4 needs it for notification parameters. M5's
newsletter delivery reuses M4's email agent.

## 3. Real-server verification

### 3.1 Jellyfin images

Verified on 2026-12-02 with the Docker Hub registry API and `docker manifest
inspect`:

| Supported line | Image | Index digest (Docker Hub) | Architectures | Also on `ghcr.io/jellyfin/jellyfin` |
|---|---|---|---|---|
| 10.11 | `docker.io/jellyfin/jellyfin:10.11.11` | `sha256:aefb67e6a7ff1debdd154a78a7bbb780fd0c873d8639210a7f6a2016ad2b35db` | amd64, arm64 | yes |
| 12.x, oldest | `docker.io/jellyfin/jellyfin:12.0` | `sha256:baba630419915985442f315f08b0cf46d9f4c8a0cc4bd38e94a6d35751dd5ef5` | amd64, arm64 | yes |
| 12.x, current | `docker.io/jellyfin/jellyfin:12.4` | `sha256:fea863d0cd9ec445985d9c75fc6ed64e38a1d2766cf0c250a33d553f4fc1b771` | amd64, arm64 | yes |

Facts observed while checking:

- 10.11.11 is the newest patch tag of its line (tags 10.11.0–10.11.11 exist).
- The 12.x line publishes minor tags (`12.0` … `12.4`) that are rebuilt, plus
  dated tags (`12.4.20261026-211555`); there is no `12.4.0` tag. Tests therefore
  pin by digest.
- The floating tag `12` exists and tracks the newest 12.x minor.
- The 12.4 image ships `ffmpeg` and `ffprobe` under `/usr/lib/jellyfin-ffmpeg/`,
  which the harness uses to generate synthetic media inside the container. The
  same path is in the 10.11.11 and 12.0 images (M0.18).
- CI pulls from GHCR (default 7). Index digests there, 2026-12-03: 10.11.11 `sha256:45f648c3…`, 12.0 `sha256:74f4d87d…`,
  12.4 `sha256:fea863d0…`; the full values are in the Dockerfiles.
- PostgreSQL images `postgres:16`, `postgres:17` and `postgres:18` exist; CI
  tests the minimum (16, A §6.4) and the newest (18).

Each pinned image lives in its own one-line Dockerfile,
`test/integration/jellyfin/<line>/Dockerfile` (`FROM
ghcr.io/jellyfin/jellyfin:10.11.11@sha256:…`), so Dependabot's `docker`
ecosystem proposes digest and patch updates as pull requests.

### 3.2 Harness

The integration workflow (M0.18) starts each image with `docker run` (not as a
job `services:` entry, because the media volume is generated in an earlier
step), then a provisioning step written as Go test code under the
`integration` build tag:

1. waits for `GET /System/Info/Public` to answer JSON;
2. completes the startup wizard through the `/Startup/*` endpoints and signs in
   as the generated administrator;
3. creates an API key for Tallyfin and test users with synthetic names;
4. generates a few seconds of video and audio with the in-image ffmpeg, creates
   movie, series, music and mixed libraries over them, and waits for the scan;
5. drives playback as a simulated client with each test user's token through
   `POST /Sessions/Playing`, `/Sessions/Playing/Progress` and
   `/Sessions/Playing/Stopped`, which makes Jellyfin produce real sessions,
   check-ins and `Sessions` websocket messages.

Tallyfin, connected with the API key, records every websocket message and
reconcile response. The recorder and allowlist redactor (M0.17) turn the
recording into a fixture under `testdata/jellyfin/<version>/`. The fixture
scanner fails the build if a fixture contains an address outside RFC 5737 /
RFC 3849, a non-synthetic name or a token.

Behaviours that need a real client application (track switching, SyncPlay) are
recorded manually with the same recorder against a disposable server, using the
procedure in M1.2, and committed only after the scanner passes.

Workflow rules:

- Job `integration (Jellyfin)`, one matrix entry per image above; runs on every
  pull request (steps exit early when no file under `internal/jellyfin`,
  `internal/ingest`, `internal/domain/play`, `internal/outbound` or
  `test/integration` changed, so the check can be required without blocking
  unrelated pull requests) and nightly in full (B11).
- The nightly run adds a non-gating entry for the floating `12` tag, so a new
  12.x minor is noticed before users report it; a scheduled failure opens or
  updates an issue, as `security.yml` does.
- `step-security/harden-runner` gets the registry hosts the job needs on its
  allow-list and nothing else; Jellyfin itself has no egress needs in the
  harness.

### 3.3 Verification register

Every behaviour below was not verified by the scope research (SCOPE PR #2 and
the documents' *(inference)* marks), or is a dependency this roadmap found
while planning (marked *roadmap*). "Gates" names what may not be implemented
until the fixture is merged.

| Id | Behaviour to verify | Method | Versions | Recorded in | Gates |
|---|---|---|---|---|---|
| V1 | Whether `NowPlayingItem` carries `ExtraType` for a local trailer or extra | automated: play a `-trailer` file next to a movie | all three | M1.1 | L2 extra filter (M1.5) |
| V2 | Which clients restart playback (new session or new play) on an audio or subtitle track change | manual recording with real clients | 12.4, plus 10.11 for any client that differs | M1.2 | L13 rejoin (M1.5) |
| V3 | Whether 10.11 applies the same played-threshold rule as 12.4 (`MinResumePct`, `MaxResumePct`, `MinResumeDurationSeconds`, audiobook values) | automated differential test: report stops at boundary positions, read `UserData.Played`, compare with Tallyfin's server-mode L9 function on the same inputs | all three | M1.1 | L9 `server` mode, the default (P1) (M1.6) |
| V4 | Body of `GET /System/Configuration/network` (or `/System/Configuration/{key}`), in particular `LocalNetworkSubnets` and `KnownProxies` | automated | all three | M1.1 | LAN/WAN from server subnets (M1.7); RFC 1918 fallback is not gated |
| V5 | Activity-log query parameters (`minDate`, paging, `hasUserId`) and whether `ActivityLogEntryStart` is open to an API key before 12.4 | automated | all three | M1.1 | activity-log backfill (M5.6) |
| V6 | Whether `GET /Devices` returns populated `AccessToken` values | automated | all three | M1.1 | nothing to implement (Tallyfin does not call `/Devices`); decides whether the redactor's secret list must cover `AccessToken` in device payloads (M0.4 adds it regardless) |
| V7 | Live TV session shape: `NowPlayingItem` of type `TvChannel`, `ChannelName`, `CurrentProgram`, position and runtime | automated if an M3U tuner served from a sidecar container yields a playable channel; otherwise manual | all three | M1.2 | Live TV fields (M1.7), live grouping in L12 (M2.2) |
| V8 | Trickplay endpoints | not scheduled: video preview thumbnails are **later** (S §3.2) | — | — | nothing baseline |
| V9 | SyncPlay: how a group of clients appears in `Sessions` (one session per member, `NowPlayingItem` per member, check-ins) | manual recording with two web clients | 12.4 | M1.2 | the SyncPlay timeline test of L3 and L16 (M1.5); the rules themselves follow documented fields and are not gated |
| V10 | *(roadmap)* How to resolve the library of a `NowPlayingItem` for library exclusion: `GET /Items/{id}/Ancestors` versus the catalogue | automated | all three | M1.1 | library exclusion at ingest (M1.4, M1.8) |
| V11 | *(roadmap)* Which Playback Reporting plugin endpoints return per-play rows without `submit_custom_query`, and the field set per plugin version | automated if the plugin installs in the harness, otherwise manual | 10.11, 12.4 | M5.5 | Playback Reporting import (M5.5) |
| V12 | *(roadmap)* What `/System/Info/Public` and the websocket answer while a 12.0 first-boot migration runs | automated: upgrade a populated 10.11.11 volume to 12.0 and to 12.4 | upgrade paths | M1.1 | `ServerUpgrading` classification (M0.16 lands a provisional rule behind this fixture) and the `Upgrading` state (M1.8) |

V13 (whether `SessionsStart` with an API key works on 10.10) was answered by
M0.18 on 2026-12-03: it fails on 10.10.7. 10.10 support was dropped the same
day, which closes V13.

Findings, from real servers (M1.1 and M1.2, 2026-12-03 and 04; fixtures in
`internal/jellyfin/testdata/jellyfin/<version>/<id>`, asserted by
`test/integration/jellyfin` on every run). 10.11.11, 12.0 and 12.4 agree unless
said otherwise.

- **V1:** yes. A local trailer is `Type` and `ExtraType` `Trailer`; a
  "behind the scenes" file is `Type` `Video`, `ExtraType` `BehindTheScenes`.
- **V3:** the same rule on all three, for video and audiobooks, with the default
  thresholds and with changed ones. Starting a track or a trailer marks it
  played before any stop (SCOPE.md L9, open).
- **V4:** `LocalNetworkSubnets` and `KnownProxies` are lists of strings, empty
  by default.
- **V5:** `minDate`, `startIndex`, `limit` and `hasUserId` work; newest first.
  An API key may send `ActivityLogEntryStart`; each push is an empty list.
- **V6:** `GET /Devices` sends no `AccessToken` field.
- **V10:** only `Ancestors?userId=` reaches the library (`CollectionFolder`, the
  id `VirtualFolders` gives). A local extra has no ancestors. On 12.x, but not
  10.11, `GET /Items` with type `Video` also returns local extras.
- **V2** (web client only, 10.11.11 and 12.4): an audio change switches a direct
  play to a transcode and back; the client sends no new start and no stop, and
  the session and item stay. `PlaySessionId`, in its reports, is empty while
  playing directly. The server's `PlayState` shows a change only at the client's
  next check-in, up to about 10 s later. An external subtitle changes only the
  stream index.
- **V7:** the item is `TvChannel` with the channel's name and number, no runtime,
  and `CurrentProgram` with its own runtime; `PlayState.LiveStreamId` is set.
  An M3U tuner takes only HTTP stream addresses.
- **V9** (12.4): each SyncPlay member is an ordinary session of its own with the
  item, its own check-ins and its own start and stop. Nothing in `/Sessions`
  marks the group.
- **V12:** while starting, with or without a migration: `/System/Info/Public`
  503 (empty, `Retry-After: 005`), then 200 with lower-case names and
  `startupWizardCompleted: false`, then 503 text; other calls 503; a websocket
  is first refused with 503, later accepted before HTTP works. The upgrades
  recorded took seconds; a large library was not tried.

## 4. M0 Foundation

Exit criteria: every item below merged; controls C1–C18, C21–C25 and C27
present with their tests, as placed in Appendix D (the OpenID Connect part of
C7 and the Jellyfin-credential part of C8 land with those features in M3; C19
and C20 are completed in M1 before ingest merges; C26 lands with the first
import surface in M5); the
integration workflow green on every image; `make check` green.

### M0.1 Package layout, layering rule and forbidden-construct lint (S)

- **Labels:** `area/ci`, `security`
- **Delivers:** the package skeleton of A §1.1 (`internal/domain/*`, adapters,
  `cmd/tallyfin`); golangci-lint rules that (a) forbid `net/http`, `database/sql`,
  `pgx` and any adapter package in `internal/domain/...` (`depguard`); (b) forbid
  constructing `http.Client`, `http.Transport` or `net.Dialer` outside
  `internal/outbound` (extends the existing `forbidigo` rule; the exemption
  comment in `.golangci.yml` becomes a `path:` rule for that package only);
  (c) forbid `os/exec` outside `_test.go` files.
- **Implements:** CLAUDE.md "dependencies point inward"; A §1.1, A §2 (B19); C4
  (lint part), C23.
- **Acceptance tests:**
  - [ ] `scripts/ci/lint-rules_test.sh` runs golangci-lint over
    `scripts/ci/testdata/lint/` packages that violate each rule and asserts one
    finding per violation, and zero findings for the allowed package paths.
  - [ ] `make check` passes on the skeleton.
- **Depends on:** nothing.
- **Legacy:** none carried. Defect avoided: the legacy importer built a bare
  `http.Client` (THREAT_MODEL §6); rule (b) makes that a build failure.

### M0.2 Configuration (S)

- **Labels:** `area/core`
- **Delivers:** `internal/config`: environment variables with a `_FILE` variant
  for every secret including the database URL; validation that fails closed
  (minimum key lengths, B18; keyring present; cache and export directory
  writable); a redacted configuration dump for the Help & Info table (M2.10).
- **Implements:** A §2.6 (`_FILE`), B18, B47; S §6 container hygiene
  (`_FILE`); S §3.13 "cache and export directories".
- **Acceptance tests:**
  - [ ] `TestLoad_SecretFromFile` and `TestLoad_FileAndEnvBothSetIsError`.
  - [ ] `TestLoad_ShortSessionKeyFailsClosed`.
  - [ ] `TestDump_RedactsEverySecretField` iterates the struct by reflection, so
    a new secret field without the `secret` tag fails the test.
- **Depends on:** M0.1.
- **Legacy:** carries `internal/config` with changes: `_FILE` for every secret
  including the database URL (legacy lacked it for the URL).

### M0.3 Migration runner, test database and schema v1 (L)

- **Labels:** `area/core`
- **Delivers:** the embedded migration runner and the `migrate` and `db-check`
  subcommands; migration `001` covering every entity of A §4 (servers,
  upstreams, credentials, identities, sessions, tokens, audit, catalogue, plays,
  stream segments, raw payloads, notifications, newsletters, exports, imports,
  settings, jobs), with the privacy columns (exclusions, retention timestamps)
  and data-scope join paths present from the start; the optional three-role
  profile (owner, app, read-only) with the app role denied `UPDATE` and `DELETE`
  on `audit_event`; a statement timeout on the app role; `internal/testdb` with
  per-test schemas.
- **Implements:** A §4.1–4.4, A §6.4; B31, B36; C16 (grant part), C18
  (statement timeout), C21 (privacy in the first schema).
- **Acceptance tests:**
  - [ ] `TestMigrate_AppliesEachMigrationInOneTransactionWithItsLedgerRow`
    (failure mid-migration leaves neither schema change nor ledger row).
  - [ ] `TestMigrate_RefusesDuplicateNumber`, `…OutOfOrder`,
    `…ChecksumMismatch`, `…DatabaseAheadOfBinary`.
  - [ ] `TestDBCheck_OfflineReportsPendingAndForeignMigrations`.
  - [ ] `TestRoles_AppRoleCannotUpdateOrDeleteAuditEvent` (three-role profile).
  - [ ] `TestSchema_StatementTimeoutSetForAppRole`.
  - [ ] `TestTestDB_NoCallerGetsOwnerRole` (each suite runs as the app role
    unless it asks for the owner role explicitly, by name, in the test).
  - [ ] CI runs the store tests against PostgreSQL 16 and 18.
- **Depends on:** M0.2.
- **Legacy:** carries the migration runner (with changes) and `testdb` (with
  changes); rewrites the playback schema (migrations 001–009) as one `001`.
  Defects fixed: missing ordering and ahead-of-binary checks; a lock key that was
  not fixed; `testdb` silently gave two suites the schema-owner role.

### M0.4 Keyring, encryption at rest and redaction (M)

- **Labels:** `security`
- **Delivers:** `internal/crypto/secretbox` with a keyring of key ids,
  AES-256-GCM, additional authenticated data binding each secret to its owner id
  and type; the `rekey` subcommand; separate HMAC keys per purpose (sessions,
  CSRF, tokens, setup) with key ids; `internal/redact` with one secret-name list
  (including `AccessToken` and `Token=` inside `Authorization: MediaBrowser`) and
  webhook-path patterns (Discord, Slack, Telegram); log-field, error-text and
  `*url.Error` redaction.
- **Implements:** A §2.6; B7, B47, B49; C1, C2; C7 (separate keys); S §3.13
  "mask sensitive information in logs" (always on).
- **Acceptance tests:**
  - [ ] `TestSecretbox_CiphertextBoundToOwnerAndType` (swapping ciphertexts
    between two upstreams fails to decrypt).
  - [ ] `TestSecretbox_DecryptsWithRetiredKeyIDAfterRotation`.
  - [ ] `TestRekey_RewritesAllCiphertextsOffline`.
  - [ ] `TestRedact_Patterns` table: every name in the list in query, header and
    JSON positions; each webhook path pattern; `*url.Error` text.
  - [ ] `TestCanary_CredentialNeverInLogsOrResponses`: a canary credential is
    configured, the full API and ingest test suites run with captured logs and
    responses, and the canary string appears nowhere (C1 "verified by"). This
    test grows with every milestone.
- **Depends on:** M0.2, M0.3.
- **Legacy:** carries `crypto/secretbox` with changes (keyring with key ids;
  the legacy open path without a key id is dropped) and `redact` as is (gains
  webhook-path patterns). Defect fixed: one HMAC key for sessions, CSRF, tokens
  and setup, without key ids.

### M0.5 Outbound: guarded transport, address policy and URL validator (L)

- **Labels:** `area/api-manager`, `security`
- **Delivers:** the bottom layer of `internal/outbound`: a dialer that resolves
  once, checks every answer against the upstream's address policy and dials the
  checked literal; the `operator-service` and `public` policies and the
  always-refused list; per-upstream allowed ports; redirect policy (`none`,
  `same-origin` with hop cap, per-hop re-validation, no body replay on 307/308,
  no cross-host `Authorization`, `Cookie`, `X-Api-Key`, `Referer`); body caps;
  timeouts; TLS 1.2 minimum with optional per-upstream CA bundle and no
  verification bypass; one URL validator used by every write path; the fuzz
  target for the validator.
- **Implements:** A §2.2; B2, B30, B48, B50; C4, C11 (outbound), C27 (URL
  validation target).
- **Acceptance tests:**
  - [ ] `TestPolicy_RefusedRanges` table covering link-local, metadata,
    `0.0.0.0/8`, multicast, reserved, documentation, IPv4-mapped forms, NAT64
    (both prefixes), 6to4, Teredo, IPv4-compatible, zone ids; each refused under
    both policies.
  - [ ] `TestDial_RebindingResolverIsRefusedAtConnect` (first answer public,
    second answer link-local).
  - [ ] `TestRedirect_ToRefusedAddressIsRefused`, `…CrossHostDropsAuthorization`,
    `…307DoesNotReplayBody`, `…JellyfinUpstreamFollowsNone`.
  - [ ] `TestBody_OverCapIsTooLargeNotTruncated`.
  - [ ] `TestValidator_SameFunctionOnEveryWritePath`: enumerates the store's
    URL-bearing columns and asserts each write path calls the validator (a new
    column without a validator call fails).
  - [ ] `FuzzValidateURL` runs in the fuzz workflow (M0.20).
- **Depends on:** M0.1.
- **Legacy:** carries `safehttp` with changes: adds 6to4, Teredo,
  `64:ff9b:1::/48` and IPv4-compatible prefixes; per-upstream ports (the legacy
  global deny list blocked SMTP).

### M0.6 Outbound: upstream registry, pipeline and typed outcomes (L)

- **Labels:** `area/api-manager`
- **Delivers:** the `upstream` and `upstream_state` tables and their store;
  `outbound.Do(ctx, upstreamID, req)` with the ten pipeline steps of A §2.3
  (not-configured, breaker, shared hold, quota, concurrency then rate, credential
  injection, send, read and classify, retry, record); `Probe` for connection
  tests; the typed outcomes of A §2.4; one breaker; persisted holds and quota
  counters keyed by HMAC; per-upstream Prometheus metrics; the User-Agent
  source.
- **Implements:** A §2.1, 2.3, 2.4, 2.5; B1, B3–B5, B8–B10, B20–B25, B26 (caller deadline), B28, B29, B44–B46
  (B6 and B27 arrive with M0.13);
  C4, C19 (per-upstream concurrency, rate, breaker), C20 (outcome part).
- **Acceptance tests:**
  - [ ] `TestDo_NotConfiguredSendsNothing`.
  - [ ] `TestDo_HoldSharedAcrossCallers` and `…HoldPastDeadlineReturnsHeldAtOnce`.
  - [ ] `TestDo_RetriesOnly429And502To504AndTransport`,
    `…RetryAfterClampedTo60s`, `…NeverSleepsPastDeadline`.
  - [ ] `TestClassify` table: every row of A §2.4, including 200 with a
    provider rate-limit body and 503 with `Retry-After`.
  - [ ] `TestDo_SuccessRecordedOnlyAfterBodyParsed`.
  - [ ] `TestBreaker_OpenHalfOpenClosed`.
  - [ ] `TestQuota_TakenImmediatelyBeforeSend_ProbeIsFree`.
  - [ ] `TestState_HoldAndQuotaSurviveRestart`; `TestState_NeverWritesUpstreamRow`.
  - [ ] `TestMetrics_LabelsAreIDsNeverURLs`.
- **Depends on:** M0.3, M0.4, M0.5.
- **Legacy:** none carried beyond `safehttp` (M0.5); the legacy had no registry.

### M0.7 HTTP server, middleware chain, problem documents and lifecycle (M)

- **Labels:** `area/core`, `security`
- **Delivers:** the fixed middleware order of A §3.1 (request id, trusted-proxy
  resolution keeping "resolved address" and "came through a trusted proxy" as
  two fields, Host allowlist, panic recovery, security headers with a Content
  Security Policy without `unsafe-inline` and `frame-ancestors 'none'` by
  default, body cap, content-type enforcement, then the auth stages added by
  M0.8–M0.11, handler deadline 20 s under a 30 s write timeout, audit hook);
  RFC 9457 problem documents with stable codes; the one list envelope and
  generic cursor; `GET /healthz`, `GET /readyz` (database reachable, cache path
  writable), `GET /api/v1/system/info`; the `serve` and `healthcheck`
  subcommands; startup and awaited shutdown order of A §6.3.
- **Implements:** A §3.1, A §6.3; B14, B15, B26, B34, B37; C10, C14, C15 (CSP);
  S §3.11 envelope, S §3.12 `status`, `get_tautulli_info`, S §3.13 "HTTP proxy
  mode", "Docker mount check", S §3.14 security headers.
- **Acceptance tests:**
  - [ ] `TestMiddleware_OrderIsFixed` asserts the chain as a list.
  - [ ] `TestForwarded_IgnoredFromUntrustedPeer` (forged `X-Forwarded-For` and
    identity header from a non-trusted peer change nothing).
  - [ ] `TestHost_NotInAllowlistRefusedForSetupAndProxyModes`.
  - [ ] `TestProblem_NoInternalTextOnDatabaseError` and
    `…PanicBecomesProblemWithRequestID`.
  - [ ] `TestCSP_HasNoUnsafeInline`.
  - [ ] `TestReadyz_FailsWhenCachePathReadOnly`.
  - [ ] `TestShutdown_HTTPThenIngestThenJobsThenPool` with a recorded order.
  - [ ] `TestDefaultInstall_ZeroOutboundRequests`: start `serve` with a fresh
    database and no upstreams and assert the guarded dialer saw no dial (C22).
    M0.13 extends it, with a fake clock, through every scheduled job's first
    interval.
- **Depends on:** M0.2, M0.3.
- **Legacy:** carries `problem`, `respond`, `params`, `patch` with changes (one
  generic cursor, one list envelope) and the middleware with changes (route
  metrics; CSP without `style-src 'unsafe-inline'`); rewrites `cmd/tallyfin
  serve`. Defects fixed: forwarded-address handling overwrote `RemoteAddr` and
  lost the "trusted proxy" fact; shutdown was not awaited.

### M0.8 Route table, authorisation and contract harness (L)

- **Labels:** `area/auth`, `security`
- **Delivers:** the single route declaration of A §3.4 from which the router
  and its enforcement are built; the explicit unauthenticated list; roles
  `admin`, `viewer`, `user` with lower roles allow-listed per route;
  `authz.Decide(principal, route)` used by middleware and `GET /api/v1/me`; the
  OpenAPI document served at `GET /api/v1/openapi.json`; the three tests of
  A §3.4. `GET /api/v1/system/info`, anonymous since M0.7, requires a
  principal.
- **Implements:** A §3.2 (`authz.Decide`), A §3.4; B12, B33, B42; C5, C13 (no
  state change on GET); S §3.11 `docs`; S §3.12 `docs`, `docs_md`; S §6 "public
  API".
- **Acceptance tests:**
  - [ ] `TestRouter_EveryRouteInTableAndEveryRowRegistered` (walks the chi
    router).
  - [ ] `TestSecurityMatrix`: route × {anonymous, `user`, `viewer`, `admin`,
    token with each scope, token of a demoted owner, revoked token, expired
    token} → allow or deny, generated from the table so a new route gets rows
    automatically.
  - [ ] `TestOpenAPI_MatchesRouteTableBothWays`.
  - [ ] `TestRoutes_NoUnsafeEffectOnGET`: every GET route runs against a
    database snapshot and the snapshot is unchanged.
  - [ ] `TestRoutes_NewRouteClosedToUserAndViewerByDefault`.
- **Depends on:** M0.7.
- **Legacy:** carries the route table and roles with changes (scope field;
  enforcement derived from the declaration), `authz` with changes (scopes and
  auth method on the principal), and the OpenAPI contract and security-matrix
  harness mechanism (content restarted, token and scope dimensions added).
  Defect fixed: declaration and enforcement were separate and could drift.

### M0.9 Owner setup, local password, sessions and CSRF (M)

- **Labels:** `area/auth`, `security`
- **Delivers:** first-run setup served alone until an owner exists, as one
  conditional insert, JSON only, same-origin, setup token printed once to the
  console; local password sign-in with argon2id (m=64 MiB, t=3, p=2), at most
  four concurrent hashes, dummy hash for unknown accounts, username normalised
  before lookup, rehash on parameter change; password change (rate-limited);
  opaque session cookies with HMAC storage, idle 12 h and absolute 7 d expiry,
  `__Host-` prefix, revocation on logout, password change and role change; CSRF
  header on cookie-authenticated unsafe methods, exemption driven by the
  verified-credential flag; post-sign-in redirect to same-origin relative paths
  only; `reset-password` subcommand; failed sign-in log line with the client
  address (switchable).
- **Implements:** A §3.2; B13, B16, B17, B18; C7 (sessions), C8, C11, C12, C13;
  S §3.14 admin password, cookie, CSRF; S §3.13 admin username/password, unmask
  IPs for failed logins.
- **Acceptance tests:**
  - [ ] `TestSetup_OnlySetupServedUntilOwnerExists`.
  - [ ] `TestSetup_ConcurrentRequestsCreateOneOwner` (race of 50 requests).
  - [ ] `TestSetup_TokenNeverLogged` (captured logs at every level).
  - [ ] `TestSignIn_UnknownUserTakesDummyHashTime` (timing job without `-race`,
    run in CI; the legacy timing test never ran there).
  - [ ] `TestSignIn_UsernameNormalisedBeforeLookup`.
  - [ ] `TestSession_IdleAndAbsoluteExpiry`, `…RevokedOnPasswordChange`,
    `…RevokedOnRoleChange`.
  - [ ] `TestCSRF_CookieUnsafeMethodWithoutHeaderRefused`,
    `…TokenRequestNeedsNoHeader`.
  - [ ] `TestRedirect_AbsoluteOrProtocolRelativeTargetRefused`.
  - [ ] Sessions are wired as `inbound.Config.Authenticate`; the session cookie
    is added to the security schemes of the OpenAPI document; M0.8's matrix and
    read-only-GET tests run with real sessions (a session read on GET may update
    only `last_seen_at`).
- **Depends on:** M0.4, M0.8.
- **Legacy:** carries `auth` (argon2id, sessions) as is; setup, audit and
  `reset-password` as is except the setup token; authentication handlers with
  changes. Defects fixed: setup token logged at WARN in plaintext; login looked up
  the raw username while accounts were stored normalised; no limit on password
  change; SQL inside handlers.

### M0.10 API tokens (M)

- **Labels:** `area/auth`, `security`
- **Delivers:** named tokens per account, `tfy_<id>_<secret>` format, HMAC-SHA256
  storage with key id, plaintext shown once, the closed scope set of A §3.3,
  optional expiry (default 90 days, non-expiring by explicit choice), last-used
  time and address written at most once a minute, individual revocation checked
  on every request, minting only from a cookie session, bounded by the owner's
  current role and data scope; `Authorization: Bearer` only; a global switch that
  disables all tokens.
- **Implements:** A §3.3; B39; C6, C11 (no credential in a URL); S §3.11
  `API_ENABLED`; S §3.13 "enable API, API key".
- **Acceptance tests:**
  - [ ] Matrix rows (in M0.8's matrix) for revoked, expired, wrong-scope and
    demoted-owner tokens, backed by stored tokens. M0.8's revoked and expired
    rows only prove that the router refuses what the authenticator rejects.
  - [ ] `TestToken_InQueryStringRefused`.
  - [ ] `TestToken_CannotMintToken`.
  - [ ] `TestToken_LastUsedWrittenAtMostOncePerMinute`.
  - [ ] `TestToken_GlobalDisableRefusesAll`.
- **Depends on:** M0.8, M0.9.
- **Legacy:** carries tokens with changes. Defects fixed: revoked tokens still
  authenticated; `last_used_at` written on every request; a token could mint
  tokens.

### M0.11 Inbound rate limits (S)

- **Labels:** `area/auth`, `security`
- **Delivers:** token buckets keyed by (class, key) for the classes of A §3.5,
  IPv6 keyed by /64, 429 with `Retry-After`, bounded memory that fails closed;
  the limiter declared per route in the table.
- **Implements:** A §3.5; B16, B21, B41; C9; S §3.14 "login rate limit".
- **Acceptance tests:**
  - [ ] `TestLimiter_SignInByAddressAndAccount`.
  - [ ] `TestLimiter_IPv6KeyedBySlash64`.
  - [ ] `TestLimiter_FullTableFailsClosed`.
  - [ ] `TestLimiter_429CarriesRetryAfter`.
- **Depends on:** M0.8.
- **Legacy:** carries the rate limiter with changes (keys for token, account,
  route; proxy hop count).
- **Moved:** the export and import concurrency class of A §3.5 goes to M5.4 and
  M5.7, which add the first routes it would apply to.

### M0.12 Audit log (S)

- **Labels:** `area/core`, `security`
- **Delivers:** the append-only `audit_event` writer and `GET /api/v1/audit`
  (`audit:read`), the audit field on the route declaration, the events of A §3.6
  that exist in M0 (sign-in, sign-out, session revocation, token lifecycle,
  setup, settings changes by key name, upstream policy changes, address-policy
  refusals), and the retention purge job kind (M0.13).
- **Implements:** A §3.6; B40; C16.
- **Acceptance tests:**
  - [ ] `TestAudit_EveryMutatingRouteDeclaresAnEvent` (from the route table).
  - [ ] `TestAudit_SettingChangeRecordsKeyNotValue`.
  - [ ] `TestAudit_RefusedDialRecorded`.
  - [ ] With the three-role profile, `TestRoles_AppRoleCannotUpdateOrDeleteAuditEvent`
    (M0.3) passes against the writer.
- **Depends on:** M0.3, M0.8.
- **Legacy:** carries audit as is.
- **Moved:** settings change events are recorded where settings are first
  written (M0.15); upstream policy changes and address-policy refusals where the
  outbound manager and server API are wired (M1.3). The writers for settings and
  refusals exist (`audit.SettingsChanged`, `audit.Upstreams`). Role changes have
  no route yet.

### M0.13 Job runner and retention jobs (M)

- **Labels:** `area/core`
- **Delivers:** the job table with leases, claim with `FOR UPDATE SKIP LOCKED`,
  the reaper, dedupe keys, per-kind retry, concurrency and timeout, schedules
  stored in the database, paced fan-out and per-run wait budget for bulk jobs;
  the retention jobs of A §6.2 that M0 data needs (audit purge, IP truncation at
  90 days to /24 and /48 with a "never store" option, raw payload retention,
  history age limit, off by default); `GET /api/v1/system/jobs` for the scheduled
  tasks table.
- **Implements:** A §6.1, 6.2; B6, B27, B37; C21 (retention, IP truncation, P5);
  S §3.13 "scheduled tasks".
- **Acceptance tests:**
  - [ ] `TestJobs_ExpiredLeaseReturnedToQueueWithAttemptIncremented`.
  - [ ] `TestJobs_DedupeKeyUniqueWhileQueuedOrRunning`.
  - [ ] `TestJobs_ScheduleSurvivesRestart`.
  - [ ] `TestJobs_DrainedAfterHTTPStopsBeforePoolCloses`.
  - [ ] `TestRetention_TruncatesIPv4To24AndIPv6To48After90Days`,
    `…NeverStoreLeavesNoAddress`.
  - [ ] `TestRetention_HistoryUnlimitedByDefault`.
- **Depends on:** M0.3.
- **Legacy:** carries `jobs` with changes (leases, reaper, dedupe key,
  persistent schedules, per-kind policy). Defect fixed: a killed job blocked its
  kind forever.
- **Moved:** paced fan-out and the per-run wait budget (B6, B27) go to M1.4, the
  first bulk job. The retention settings are environment variables until there
  is a settings page. Notification bodies and expired exports are purged by the
  milestones that create them (M4, M5).

### M0.14 Structured logs and metrics endpoint (S)

- **Labels:** `area/core`
- **Delivers:** structured logs to standard output with the redactor applied,
  run-time debug level, username masking switch; `/metrics` requiring a token
  with `metrics:read` or a configured network allowlist; route metrics.
- **Implements:** A §2.5, A §3.7 (`/metrics`); B44, B51; S §6 rank 10
  (Prometheus); S §3.13 debug logging, mask usernames, logs.
- **Acceptance tests:**
  - [ ] `TestMetrics_AnonymousRefused`, `…TokenWithMetricsReadAllowed`,
    `…AllowlistedNetworkAllowed`.
  - [ ] `TestLog_UsernameMaskedWhenSwitchOn`.
  - [ ] `TestLog_DebugLevelChangesWithoutRestart`.
- **Depends on:** M0.7, M0.10.
- **Legacy:** carries `metrics` with changes (route and per-upstream metrics).

### M0.15 Settings registry (S)

- **Labels:** `area/core`
- **Delivers:** the `setting` table read and written through a key allowlist
  with a type and validator per key; `GET` and `PATCH /api/v1/settings`; secrets
  write-only (`configured: true`, empty keeps, explicit clear removes).
- **Implements:** A §2.6 (write-only), A §4.4 (`setting`); B7, B32; C3, C17;
  S §3.12 `get_settings`.
- **Also:** record each change with `audit.SettingsChanged` (from M0.12).
- **Acceptance tests:**
  - [ ] `TestSettings_UnknownKeyRefused`.
  - [ ] `TestSettings_SecretNeverReturned_ConfiguredFlagOnly` (contract test
    over every secret key).
  - [ ] `TestSettings_EmptySecretKeepsStoredValue`, `…ExplicitClearRemoves`.
- **Depends on:** M0.8, M0.4.
- **Legacy:** none carried beyond `patch` (M0.7).
- **Done with no keys:** the allowlist is empty. A milestone that reads a
  setting declares it in `settings.Definitions`. Retention stays in environment
  variables: through the API, a stolen session or `settings:write` token could
  shorten it and have history deleted.

### M0.16 Jellyfin client on the API manager (L)

- **Labels:** `area/api-manager`
- **Delivers:** `internal/jellyfin`: a typed client whose every call goes through
  `outbound.Do` for a `jellyfin` upstream; the `Authorization: MediaBrowser
  Client, Device, DeviceId, Version, Token` header on HTTP and on the websocket
  handshake, never `api_key`; the websocket transport dialled through the guarded
  dialer, with the 1 MiB per-message cap and `KeepAlive`; typed decoding of
  `SessionInfoDto` that preserves unknown enum values and tolerates the version
  differences of S §2 and A §2.7; the calls of A §2.8 needed by M1 and M2;
  `ServerUpgrading` detection (provisional rule from A §2.4 until V12); the
  snapshot decoder fuzz target.
- **Implements:** A §2.7, 2.8; S §2 consequences; P2; C1 (never in URLs), C4,
  C27 (snapshot decoding target).
- **Acceptance tests:**
  - [ ] `TestClient_SendsMediaBrowserHeaderNeverQueryKey` on HTTP and websocket
    handshake (asserted at the fake server).
  - [ ] `TestClient_401IsCredentialRejected`, `…500IsUnavailable`,
    `…StartupPageIsServerUpgrading`.
  - [ ] `TestDecode_UnknownEnumPreserved`, `…HardwareAccelerationTypeCasing`,
    `…VersionStringWithoutLeading10`.
  - [ ] `TestDecode_FixturesForEachVersion` against M0.18 recordings.
  - [ ] `FuzzDecodeSessions`.
  - [ ] Websocket library licence recorded and GPL-3.0-compatible (M0.20 gate).
- **Depends on:** M0.6, M0.17.
- **Legacy:** carries the `jellyfin` client with changes (one request helper,
  typed errors). Defects fixed: the key was placed in the websocket URL
  (`api_key=`); status classification matched a prefix that never occurred, so
  401 and 500 were recorded as "unreachable".
- **Order:** M0.17 was done first, since this depends on it.
  `TestDecode_FixturesForEachVersion` needs M0.18 recordings and M0.18 depends
  on this milestone, so that test lands with M0.18.
- **Done with:** decode tests run against the fake's documents; nothing here has
  met a real server before M0.18. `HardwareAccelerationType` casing was not found
  to differ in Jellyfin's source. The client has no caller until M1.3, which
  wires the outbound manager. Calls for activity log, media segments and
  sign-in on behalf of a user land with M5.6, later work and M3.4.

### M0.17 Fake Jellyfin, recorder, redactor and fixture scanner (M)

- **Labels:** `area/ingest`
- **Delivers:** `internal/testfake/jellyfin`: HTTP and websocket fake driven by
  scripted timelines (sessions, users, items, sign-in), with fault injection
  (drops, 401, 503, oversize bodies, redirects to a refused address, startup
  page, silence past the keep-alive limit) and per-version response shapes
  (10.11, 12.x); a recorder that captures real traffic into fixtures; an
  allowlist redactor; the fixture scanner (RFC 5737 / RFC 3849 addresses only,
  synthetic names, no tokens) run by `make check`; `testtime`.
- **Implements:** A §5.3; C19 (request-count assertions need it); ARCHITECTURE
  §7 rule that fixtures are synthetic.
- **Acceptance tests:**
  - [ ] `TestFake_ScriptedTimelineReplaysInOrder`.
  - [ ] `TestFake_CountsRequestsPerEndpoint` (used by C19 tests).
  - [ ] `TestRedactor_DropsEveryFieldNotOnAllowlist`.
  - [ ] `TestScanner_RejectsNonDocumentationAddress`, `…RejectsTokenShapedValue`.
- **Depends on:** M0.1.
- **Legacy:** carries `testfake/jellyfin` with changes (scripted timelines,
  users, sign-in, items, newer versions); `testtime` and the fixture scanner as
  is. Nothing environment-specific is copied; legacy fixtures are not carried,
  they are re-recorded.
- **Done with:** shapes written from the field names of `SessionInfoDto`, not
  recorded. 12.x lacks
  `NowPlayingQueueFullItems` and derives session ids per user. The startup page
  is provisional until V12.

### M0.18 Real-Jellyfin integration workflow (L)

- **Labels:** `area/ci`
- **Delivers:** the workflow and provisioning of section 3.2 for the images
  of section 3.1; contract tests that run every `internal/jellyfin` call against
  each image; the recording mode that writes fixtures; the nightly schedule with
  the floating-tag canary and failure issue; Dependabot `docker` entries for the
  pinned Dockerfiles.
- **Implements:** A §5.3 (nightly real containers); B11; S §1.1 decision 2
  (supported versions).
- **Acceptance tests:**
  - [ ] Workflow green on 10.11.11, 12.0 and 12.4: the API key
    subscribes to `Sessions`, a simulated play appears in the next snapshot.
  - [ ] `TestIntegration_ContractEveryClientCall` per image.
  - [ ] A deliberately broken pin (wrong digest) fails the job, proving the pin
    is used.
  - [ ] Provisioning confirms the in-image ffmpeg path on every image.
- **Depends on:** M0.16, M0.17.
- **Legacy:** none (the legacy ran no real-version CI).
- **Done with:** run on four images including 10.10.7, where the API key
  received no `Sessions` snapshot. 10.10 support was then dropped
  (2026-12-03); the lines are `10.11`, `12-oldest` and `12-current`. The broken
  pin was checked by hand and once in CI.
- **Found, for later milestones:**
  - M1.7: `PlayState.PlayMethod` reads `DirectPlay` while `TranscodingInfo` is
    already present, until a client report arrives after the server has seen the
    transcode.
  - M1.10: images carry `Last-Modified` and no `ETag`.
  - M2.1: `GET /Items` without `includeItemTypes` also returns folders, and on
    12.4 a row is removed after paging, so a page can be short or empty before the
    end. `Client.Items` filters by type. 10.11 ignores
    `minDateLastSaved` for an API key, so each incremental sync there reads the
    whole catalogue.

### M0.19 Container image, Compose example and container tests (M)

- **Labels:** `area/ci`, `security`
- **Delivers:** a multi-stage `Dockerfile` (digest-pinned bases, static binary,
  non-root user, configurable UID/GID, read-only root filesystem, one writable
  volume, no capabilities, `HEALTHCHECK` using `tallyfin healthcheck`); a
  `compose.example.yaml` with `tallyfin` and `postgres` and `_FILE` secrets;
  CI jobs: Dockerfile lint, image build, container tests, image vulnerability
  scan and an SBOM artifact, all added to `Security Summary` where they are
  scanners; `docker` in Dependabot; `go-version-check` covers the Dockerfile.
  Images are built in CI but not published (M6.1).
- **Implements:** A §8 (Compose), C24, C25 (scanning, SBOM generation); S §6
  container hygiene; CI.md "Not here yet" Dockerfile row.
- **Acceptance tests:**
  - [ ] Container test: process UID is not 0; writing outside the volume fails;
    `CapEff` is zero; `healthcheck` fails when the database is down.
  - [ ] `compose.example.yaml` boots to a passing `/readyz` in CI.
  - [ ] The image scan fails the build on a fixable critical or high finding
    (verified once with a known-vulnerable base in a throwaway branch).
- **Depends on:** M0.7.
- **Legacy:** carries the Dockerfiles with changes (digest-pinned images, no root
  init container).
- **Done with:** UID and GID are set when the container is run (`user:` in
  Compose), not at build; `/var/lib/tallyfin` has mode 1777 so that a new volume
  accepts any of them. The container test inspects the running process from a
  second container in its process namespace, as the image has no shell. The scan
  was seen to fail on a `debian:12.0` base, locally and once in CI. The jobs are
  `container tests` (CI), `Dockerfile Lint` and `Container Scan` (Security).

### M0.20 Fuzz workflow and licence gate (S)

- **Labels:** `area/ci`, `security`
- **Delivers:** a fuzz workflow (nightly, and short runs on pull requests that
  touch a package with fuzz targets) that discovers every `Fuzz*` target and
  fails when none run; a dependency licence check (Go modules now, npm from
  M1.11) that fails on licences incompatible with GPL-3.0; crashers committed as
  regression inputs.
- **Implements:** C25 (licence check), C27; B38 (licence check); CI.md "Fuzzing
  workflow" row.
- **Acceptance tests:**
  - [ ] `scripts/ci/fuzz_test.sh`: the discovery script exits non-zero on a tree
    with no targets and lists the targets on a tree with targets.
  - [ ] The licence check fails on a fixture module declaring an incompatible
    licence.
- **Depends on:** M0.1 (targets arrive with M0.5 and M0.16).
- **Legacy:** carries the fuzz script with changes. Defect fixed: zero fuzz
  targets while the fuzz step passed.
- **Done with:** the tests are `scripts/ci/fuzz_test.sh` and
  `scripts/ci/licence-check_test.sh`. The licence check is `go-licenses` with an
  allow-list, so an unknown or missing licence fails too. It is the
  `Licence Check` job in Security, covered by `Security Summary`; fuzzing is the
  `Fuzz` workflow.

## 5. M1 Live activity

Exit criteria: a real Jellyfin server of each supported version can be added in
the setup wizard and observed; every L-rule test listed below green; V1, V3,
V4, V10, V12 and V13 fixtures merged, and V2 for at least the web client; C19
and C20 tests green; frontend CI live.

### M1.1 Automated verification fixtures (M)

- **Labels:** `area/ingest`
- **Delivers:** harness scenarios and committed fixtures for V1, V3, V4, V5, V6,
  V10, V12 and V13 on every image they name; a short findings note per
  behaviour appended to section 3.3 of this file and, where a fact changes, to
  SCOPE.md by the same pull request.
- **Implements:** section 3.3; S §5.1 (facts), L2, L9 (P1), S §2.
- **Acceptance tests:**
  - [ ] One fixture per (behaviour, version) committed and passing the scanner.
  - [ ] `TestServerModeWatched_AgreesWithJellyfinPlayed` (V3) over the boundary
    table for each version.
  - [ ] `TestUpgrade_StartupPageClassifiedServerUpgrading` (V12) replays the
    recorded migration responses.
- **Depends on:** M0.18.
- **Legacy:** none.
- **Done with:** each fixture is recorded by a test that asserts the behaviour,
  so the integration workflow repeats it; the upgrade is
  `scripts/ci/jellyfin-upgrade.sh`, run for both 12.x lines. Fixed on the way:
  `Client.Ancestors` takes a user; the placeholder startup answer is
  `server_upgrading` (`outbound.ErrStarting`). `domain/play.ServerWatched` is
  the server mode of L9, ahead of M1.6.

### M1.2 Recorded real-client fixtures (M)

- **Labels:** `area/ingest`
- **Delivers:** the manual recording procedure (`docs/fixtures.md`: disposable
  server, synthetic users and media, recorder flags, scanner run) and fixtures
  for V2 (track changes) with the web client and every other client the owner
  can record, V7 (Live TV) when the automated tuner route fails, and V9
  (SyncPlay).
- **Implements:** section 3.3; L13, S §3.2 Live TV row.
- **Acceptance tests:**
  - [ ] Fixtures committed per client and version, scanner clean.
  - [ ] Each fixture replays through the fake Jellyfin into the M1.5 timeline
    tests.
- **Depends on:** M0.17.
- **Legacy:** none.
- **Done with:** the web client only (section 12 item 3), scripted with
  Playwright in `test/integration/jellyfin/web` and run by the integration
  workflow, so there is no hand procedure; `docs/fixtures.md` describes it. Live
  TV needed no sidecar: the tuner's channel is the server's own stream of a file.
  The fixtures replay through the fake (`fake.Step.Recorded`) into
  `internal/jellyfin/clients_test.go`; replaying them into the play timelines is
  M1.5's, whose tests name them.

### M1.3 Server onboarding and server API (M)

- **Labels:** `area/api-manager`
- **Delivers:** `POST/GET/PATCH/DELETE /api/v1/servers` creating a server and its
  `jellyfin` upstream; URL validated by M0.5; identity from `GET
  /System/Info/Public` (`Id` unique as `jellyfin_system_id`, version), details
  from `GET /System/Info`; thresholds from `GET /System/Configuration` and
  network snapshot from `GET /System/Configuration/network` stored on the
  server; credential change; connection test by `Probe` with the sanitised
  first line only; `GET /api/v1/servers/{id}/status`; a warning when an
  `http://` URL points at a non-private address; deep-link URL; audit events.
- **Implements:** A §2.7, 2.8, A §4.1; S §1.1 decision 4 (multi-server), S §2;
  S §3.12 `get_server_list`, `get_servers_info`, `get_server_identity`,
  `get_server_info`, `get_server_id`, `get_server_friendly_name`,
  `server_status`; S §3.13 server tab and server identifier rows; B8, B9; C4.
- **Also:** give the outbound manager `audit.Upstreams` as its events, and
  audit server and upstream policy changes (from M0.12). Give it the registry
  `/metrics` serves too (from M0.14).
- **Acceptance tests:**
  - [x] `TestServers_SameSystemIDTwiceRefused`.
  - [x] `TestServers_CredentialWriteOnly` (contract).
  - [x] `TestServers_ProbeReturnsTypedOutcomeAndFirstLineOnly`.
  - [x] `TestServers_PlainHTTPToPublicAddressWarns`.
  - [x] `TestServers_URLWithBasePathKept`.
- **Depends on:** M0.6, M0.8, M0.16.
- **Legacy:** carries the server handlers' tests as reference only; handlers
  rewritten for per-upstream wiring.
- **Done with:** the routes above plus `POST /api/v1/servers/{id}/test`. A new
  address needs the API key again, and a changed address or key must reach the
  same `Id`. A server with plays cannot be removed (`server_has_history`). No
  route changes an upstream's policy yet, so only server changes are audited;
  the route that adds one audits it. The address warning and the thresholds and
  subnets are as of the last add or credential change.

### M1.4 Users and libraries sync, exclusions (M)

- **Labels:** `area/ingest`
- **Delivers:** the users and libraries sync job (`GET /Users`, `GET
  /Library/VirtualFolders`; 12 h, on connect, manual via
  `POST /api/v1/servers/{id}/sync?kind=users|libraries`); `jellyfin_user` and
  `library` rows with keep-history, archived, excluded flags; user matching by
  id, never by name (L17); a failed sync never deletes a user or library (C20);
  item-to-library resolution for exclusions (gated by V10).
- **Implements:** S §3.6 refresh rows, S §3.12 `refresh_users_list`,
  `refresh_libraries_list`; S §3.13 refresh interval; THREAT_MODEL §8 user and
  library exclusion; C20, C21.
- **Also:** paced fan-out and a per-run wait budget in `jobs` (B6, B27, from M0.13).
- **Acceptance tests:**
  - [x] `TestSync_UnavailableNeverDeletesUsers` (fake returns 503).
  - [x] `TestSync_RenamedUserMatchedByID`.
  - [x] `TestExclusion_LibraryResolvedFromFixture` (V10).
- **Depends on:** M1.3, M0.13. Gated by V10 for library exclusion.
- **Legacy:** none carried (legacy sync lived in ingest).
- **From M1.1:** resolve a library with `Client.Ancestors(item, user)` and take
  the `CollectionFolder`; an extra has none, and L2 ignores extras anyway.
- **Moved:** `TestExclusion_ExcludedUserNotStoredAnywhere` goes to M1.8, the
  first code that stores a play. Auto-unarchive goes to M2.7, with archiving.
- **Done with:** `internal/serversync`. What a successful answer no longer lists
  is marked `deleted_at`; an empty user list is a failure.
  `serversync.Service.Excluded` is the exclusion check for M1.8: on an error the
  play must not be stored. The flags are set only in the database until M2.7.
  `jobs.FanOut` paces a run and bounds it by a deadline; the failure breaker of
  B27 is the upstream's own.

### M1.5 Play domain: identity and lifecycle (L)

- **Labels:** `area/ingest`
- **Delivers:** `internal/domain/play.Apply(state, snapshot, now, settings) →
  (state', events)` for observation and continuity (L1), recordable sessions
  (L2), play-instance identity (L3), item and user change (L4), restart (L5),
  end of play with every L8 row, rejoin (L13), and server identity across
  upgrades (L19); open instances as data the adapter persists.
- **Implements:** L1, L2, L3, L4, L5, L8, L13, L19; S §5.2 defaults; C20; B24.
- **Acceptance tests** (each a scripted snapshot timeline, no database):
  - [x] L1: two snapshots across a websocket drop are not continuous.
  - [x] L2: Tallyfin's own device ignored; no `NowPlayingItem` ignored;
    `Trailer`, `Photo`, `Book` not recorded; extra ignored (gated by V1).
  - [x] L3: two consecutive episodes in one session produce two instances.
  - [x] L4: alternate `MediaSourceId` or track change is not an item change.
  - [x] L5: watch to 95 %, seek to 0:10, two instances, the first watched.
  - [x] L8: one test per table row, including "failed poll alone never closes".
  - [x] L13: the recorded track-change fixture yields one play (gated by V2).
  - [x] L19: a 10.11 to 12.0 upgrade timeline (from V12) closes plays at
    `ServerRestarting` and the new `Session.Id` derivation creates no duplicate.
  - [x] SyncPlay timeline (V9) yields one play per member.
  - [x] Property test: random snapshot sequences never produce two open
    instances for one key.
- **Depends on:** M1.1 (V1, V12), M1.2 (V2, V9).
- **Legacy:** carries the `ingest` transition logic and the normalizer property
  test with changes. Defects fixed: stop-event id pairing; season and episode 0
  dropped.
- **From M1.2:** the web client's track change is one session throughout with no
  stop (`*/v2/tracks.200.json`), so L13's rejoin is not exercised by it: test the
  rejoin with a scripted timeline. SyncPlay is `12.4.0/v9/syncplay.200.json`.
- **Done with:** `Apply` takes an input union (`Snapshot`, `SocketLost`,
  `Unreachable`, `ServerRestarting`, `TallyfinStarted`, `AdminClose`) rather
  than only a snapshot. The recordings replay through `ingest.Observe` in
  `internal/ingest`, because domain packages import no adapter. Season and
  episode 0: nothing here reads them; the title snapshot is M1.8's.
- **For M1.8:** persist all of `play.State`, including `Held`, `Rejoinable` and
  each open play's `CheckIn`, `CheckInAt` and `ReachedWatched` (A §4.3 lists no
  columns for these); send `Unreachable` only when neither the websocket nor a
  poll works, and keep sending it on a timer when no request is made; set
  `Session.Excluded`; test that season 0 and episode 0 are stored.

### M1.6 Play domain: accounting (M)

- **Labels:** `area/ingest`
- **Delivers:** time crediting (L6) in integer milliseconds, pause accounting
  (L7), watched (L9, `server` and `fixed` modes), counted plays (L10), duration
  (L11), initial versus continued (L14), user attribution and participants (L17),
  with the watched rule stored on each play.
- **Implements:** L6, L7, L9, L10, L11, L14, L17; P1, P3; S §5.2.
- **Acceptance tests:**
  - [x] L6 invariant `play_ms + paused_ms + unobserved_ms = stopped_at −
    started_at` as a property test.
  - [x] L6: credit stops at `last_checkin + checkin_grace`.
  - [x] L7: a 3 s pause inside a 5 s interval counted once with 3 s ± latency.
  - [x] L9: server mode table per version (gated by V3); a track needs
    `watched_percent(track)`, 50 by default, in both modes; fixed mode table;
    zero runtime gives not watched and null percent; Live TV "live".
  - [x] L10: track under 30 s always counts; 14 s of a 3-minute track kept with
    `counted=false`.
  - [x] L14, L17: `AdditionalUsers` stored as participants, not credited.
- **Depends on:** M1.5; gated by V3 for `server` mode.
- **Legacy:** carries the accounting logic with changes. Defect fixed: each gap
  was rounded to whole seconds and drifted.
- **Done with:** L11 needs no code: a play's duration is `PlayedFor`.
  `Participants` are on the play the rules return; storing them is M1.8.
- **For M1.8:** also persist `State.Stops` and each open play's accounting
  fields; remove excluded users from `Session.AdditionalUserIDs`. Check on a
  real server whether a paused client keeps checking in: in the V9 recording the
  web client sent none during a 12 s pause, and L8 ends a play that stops
  without one at `last_checkin + checkin_grace`.

### M1.7 Play domain: stream projection and derived fields (M)

- **Labels:** `area/ingest`
- **Delivers:** per-snapshot projection of play method and each selected
  stream (source and delivered properties), stream segments and stream-change
  events (L15); derivations with their markers: bitrate source label, transcode
  speed, burn-in from `TranscodeReasons`, server HW setting, delivered range and
  Atmos only when direct, LAN/WAN/unknown classification (gated by V4) with the
  shared-private-address warning, Live TV fields (gated by V7), header counts and
  estimated bandwidth; the S §8 rule that a missing datum is "not reported".
- **Implements:** L15, L16 (live count); S §3.2 every baseline row; S §8; S §6
  rank 7 (per-stream detail).
- **Acceptance tests:**
  - [x] L15: audio track switch closes one segment, opens another, records a
    `stream_change` with cause `audio_track`, emits `on_change` event.
  - [x] `TestDerive_BurnInFromTranscodeReasons`, `…HWSettingNeverClaimedAsUsed`,
    `…DeliveredRangeOnlyWhenDirect`.
  - [x] `TestNetwork_ClassifiesAgainstServerSubnets` (V4 fixtures) and
    `…FallsBackToRFC1918`, `…ManyUsersOnePrivateAddressIsUnknown`.
  - [x] `TestProjection_MissingFieldIsNotReportedNeverZero`.
- **Depends on:** M1.5; gated by V4 and V7 for those fields.
- **Legacy:** none (legacy stored no per-stream segments).
- **From M1.2:** stream changes arrive up to a check-in (about 10 s) late; Live
  TV has no item runtime, and its channel name is the item's `Name`.
- **Done with:** the shared-address warning is `State.SharedAddresses`, and the
  header counts are `play.Summarise`; nothing shows either until M1.9. No
  recording holds both a track change and a `TranscodingInfo`: the transcode
  derivations are tested with constructed sessions, shaped by
  `get-sessions.200.json` and the fake.
- **For M1.8:** persist each play's `Segment`, `InitialPlayMethod`, `Network` and
  `RemoteAddress`; a segment's `valid_to` is the next change's time or the play's
  end, whichever is earlier; set `Settings.LocalSubnets` from the server; do not
  persist `State.SharedAddresses` (recomputed each snapshot, and not an address
  to keep when addresses are not stored).

### M1.8 Ingest adapter (L)

- **Labels:** `area/ingest`
- **Delivers:** per-server ingest goroutine under a per-server advisory lock;
  the connection state machine of A §5.1 (`Connecting`, `Subscribed`,
  `Degraded`, `Down`, `Backoff`, `Upgrading`, `Restarting`,
  `CredentialRejected`); `SessionsStart "0,<sessions_interval>"`, `KeepAlive`
  every 30 s, reconcile `GET /Sessions?activeWithinSeconds=960` every 60 s
  (floor 30 s, never faster); one transaction per snapshot writing plays,
  segments, changes and raw payloads (redacted, `DeviceProfile` dropped,
  deduplicated, excluded users and libraries filtered first); open plays as
  rows so a restart resumes them; ingest connection history per server; playback
  gauges on `/metrics`.
- **Implements:** A §5.1, 5.2, A §4.3 raw payload rules; S §1.1 decision 3;
  L1, L8 (adapter side); C19, C20, C21; B24; S §6 rank 6 (low load), rank 10
  (playback gauges).
- **Also:** with `TALLYFIN_STORE_ADDRESSES=false`, store no address on a play
  and strip it from raw payloads (from M0.13).
- **Acceptance tests:**
  - [x] `TestIngest_RequestCountsBounded`: over a scripted hour the fake sees one
    websocket, at most 61 reconcile polls and no other session call (C19).
  - [x] `TestIngest_PollFloorNeverBelow30sInAnyState`.
  - [x] `TestIngest_DroppedWebsocketKeepsPlaysOpen` and
    `…ServerDownClosesAfterServerDownCloseAfter` (C20).
  - [x] `TestIngest_CrashMidPlayResumes` (kill the process between snapshots,
    restart, play continues, `tallyfin_restart` only if the session vanished).
  - [x] `TestIngest_TwoReplicasOneWriterPerServer`.
  - [x] `TestExclusion_ExcludedUserNotStoredAnywhere` (no play, no raw payload,
    no address after a scripted play; from M1.4).
  - [x] `TestRawPayload_NoSecretAndNoDeviceProfile`, `…ExcludedUserNeverStored`.
  - [x] Integration (M0.18): a simulated play on each image produces one closed,
    counted play with the expected `play_ms` within the receive-latency bound.
- **Depends on:** M1.4, M1.5, M1.6, M1.7, M0.13.
- **Legacy:** carries the single write path and per-server loop with changes.
  Defects fixed: one advisory lock for all servers; open plays in an unlogged
  table were emptied by a crash; a normalised copy was stored instead of the raw
  payload.
- **From M1.1:** a starting server answers calls other than
  `/System/Info/Public` with `rate_limited` or `unavailable`, and may accept the
  websocket: ask the public information before concluding either.
- **Done with:** the state machine is derived from facts the worker holds
  (ARCHITECTURE 5.2), not set by transitions. The lease is a connection outside
  the pool that also makes the writes. `ingest_state` holds the whole state of
  the play rules as JSON beside the play rows; `play_stream.decision` may be
  null, which is a decision Jellyfin did not report. The raw payload also drops
  `NowPlayingQueue`, `NowPlayingQueueFullItems` and `NowViewingItem`, which name
  other items than the one played, and a string that looks like a link or a
  header is redacted; `RemoteEndPoint` leaves raw payloads with the address
  truncation of M0.13. `ingest_connection` is purged with the audit log. The
  intervals (`sessions_interval` 5 s, `reconcile_interval` 60 s, restart wait 30 s)
  are constants until the settings of SCOPE 5.2 exist; notification events are
  not enqueued until M4. The integration test uses the track and 25 s of play, so
  that the play counts under `min_play_track`; it keeps the plays in memory,
  because that job has no PostgreSQL.
- **Not settled:** whether a real client keeps checking in while paused. The
  simulated player reports what the test says, so it cannot show it; the V9
  recording has no check-in during a 12 s pause. A client that does not leaves a
  paused play to end at `last_checkin + checkin_grace` (L8), which would end a
  long pause as a stop. It needs a recording of the web client paused for
  longer than `checkin_grace`.
- **For M1.9:** `Service.Statuses` and `play.Summarise` of each worker's open
  plays are what live activity and the header need; the worker keeps them
  private today (`view` in `internal/ingest/service.go`), published to
  `/metrics` only.

### M1.9 Live activity API, Server-Sent Events and stream control (M)

- **Labels:** `area/ingest`
- **Delivers:** `GET /api/v1/activity` (open plays, all servers); the SSE broker
  at `/api/v1/events` with per-event authorisation against the subscriber's
  scope, periodic session re-validation and `Last-Event-ID` resume; the
  activity refresh setting as a debounce; `POST /api/v1/activity/{id}/stop` with
  optional message (`sessions:control`, audited), reporting "stop requested" and
  then whether the next snapshot still shows the play;
  `POST /api/v1/maintenance/close-open-plays` per server (L8 `admin`).
- **Implements:** A §3.7; S §1.1 decision 5; S §3.2 live refresh and terminate;
  S §3.12 `get_activity`, `terminate_session`, `delete_temp_sessions`; S §3.13
  activity refresh interval; S §6 rank 2.
- **Acceptance tests:**
  - [x] `TestSSE_EventFilteredByScope` (a principal without access receives
    nothing for that play).
  - [x] `TestSSE_ResumeFromLastEventID`.
  - [x] `TestSSE_RevokedSessionDisconnected`.
  - [x] `TestStop_204FromJellyfinReportedAsRequestedNotStopped`.
  - [x] `TestStop_AuditedWithActorAndTarget`.
  - [x] No data race under `-race` with 100 subscribers.
- **Depends on:** M1.8, M0.8.
- **Legacy:** carries SSE with changes (`Last-Event-ID`, per-event
  authorisation). Defect fixed: a data race in the broker.
- **Done with:** `internal/live` (broker, `TestBroker_NoRaceWithManySubscribers`
  is the 100-subscriber test), `ingest.Service.Activity/Stop/CloseOpen`, the
  routes in `internal/web/activity.go`, `inbound.Route.Stream`, the setting
  `activity.refresh_seconds`, and `store.Links`. The events and the activity list
  are in memory of the process that holds the lease (ARCHITECTURE 3.7, 6.3), not
  read from `ingest_state`; with one active replica that is the same set. The
  description of an open play (title, client, device) is kept in `ingest_state`
  so that it survives a restart.
- **Not settled:** whether a real client obeys `Stop` and shows `Message`: the
  integration job has no simulated client that reacts to either, so `Stop` was
  tested against a stand-in connection only. Events carry only the play's own
  user, not its `Participants` (L17), so an account linked to a participant is
  not told of the play. The `user` role is filtered by linked users only; the
  library rule of M3.5 is not applied yet.
- **For M1.12:** the activity page reads `/api/v1/activity` once, then applies
  events, and reads again on `resync`.

### M1.10 Image proxy and cache (M)

- **Labels:** `area/api-manager`, `security`
- **Delivers:** `GET /api/v1/images/{server}/{item}/{type}?tag=&maxWidth=`
  building the Jellyfin path itself (no URL accepted), conditional requests with
  `If-None-Match`, a disk cache in the writable directory with daily purge,
  `POST /api/v1/maintenance/clear-cache?kind=images`.
- **Implements:** A §2.2 (no URLs from responses), A §2.8 images; B46; C4;
  S §3.2 artwork; S §3.12 `pms_image_proxy`, `delete_image_cache`; S §3.13 cache
  images, image proxy.
- **Acceptance tests:**
  - [x] `TestImages_RejectsAnythingButIDsAndKnownTypes`.
  - [x] `TestImages_ConditionalRequestReusesCache`.
  - [x] `TestImages_UserCannotFetchItemOutsideScope` (data scope hook; rows
    filled in M3.5).
- **Depends on:** M1.3.
- **Legacy:** none (legacy proxy not carried).
- **Done with:** `internal/images` (cache), `internal/web/images.go`, the job
  `image.purge`, the setting `images.cache`. Jellyfin sends no `ETag` for
  images, so the server is asked with `If-Modified-Since`; `If-None-Match` is
  what a browser sends Tallyfin. The size (512 MiB) and age (30 days) of the
  cache are constants.
- **For M3.5:** the `user` scope is "an item one of the linked users has
  played" (`store.Links.Played`). It does not cover a series or season picture
  of a played episode; the library rule replaces it.
- **Not settled:** the pictures of a deleted server stay in the cache, and can
  be served while fresh, until the purge or a clear removes them.

### M1.11 Web app foundation and frontend CI (L)

- **Labels:** `area/web`, `area/ci`
- **Delivers:** `web/` with the legacy tooling (Vite, React, TypeScript, Vitest,
  type-aware ESLint), an API client and mocks generated from the OpenAPI
  document, the application shell and light theme, externalised strings (English
  only), no inline styles (CSP), `rel="noreferrer noopener"` enforced on outbound
  links by a lint rule, no raw-HTML rendering of upstream data enforced by a lint
  rule; the logo (`docs/assets/logo-light.png`, `logo-dark.png`, following the
  theme) in the shell and on the sign-in page; the built app embedded in the
  binary. CI: `validate (frontend)` job and
  the `frontend` Codecov upload, npm in Dependabot, `javascript-typescript` in
  CodeQL, frontend dependency audit added to `Security Summary`, npm licences in
  the M0.20 gate.
- **Implements:** A §1 (embedded app), A §7 web row; C15 (React escaping, CSP);
  S §6 translations framework; S §3.13 anonymous redirect for outbound links;
  CI.md "Not here yet" frontend row.
- **Acceptance tests:**
  - [x] Lint fixture: `dangerouslySetInnerHTML` and a target-blank link without
    `noreferrer` each fail lint.
  - [x] `TestEmbed_ServesIndexWithCSPNonceFreeStyles` (no inline style
    attributes in the built HTML).
  - [x] Contract test: generated client types compile against the current
    OpenAPI document; a drift fails CI.
  - [ ] `validate (frontend)` and the `frontend` flag appear on a pull request;
    then added to the required checks.
- **Depends on:** M0.8.
- **Legacy:** carries web tooling, API client, shell, components and stylesheet;
  pages rebuilt.
- **Done with:** `web/` (Vite, React, TypeScript, Vitest), `internal/webui`
  (embedded, served for every GET no route matches outside `/api`),
  `openapi-fetch` and `openapi-msw` typed by the generated `schema.gen.ts`
  (the mocks are written by hand and type-checked against the document, not
  generated). Rebuilt rather than carried: the legacy pages, API client and
  stylesheet were for another API. The logos in `web/src/assets` are 640 px, transparent-background
  copies of `docs/assets`, which are 1 MB each. The licence gate reads the
  licence each package declares in the lock file.
- **Open:** `validate (frontend)` runs and is a required check. Codecov
  rejects the `frontend` upload, as it does the backend one, until the
  `CODECOV_TOKEN` secret is set.
- **For M1.12:** the sign-in page shows the logo and no form, and the activity
  page is a placeholder.

### M1.12 Setup wizard, sign-in page and live activity page (L)

- **Labels:** `area/web`
- **Delivers:** `/welcome` (owner account, then first server with connection
  test), sign-in page showing only enabled methods, sign-out; the activity page
  with a card per play: every S §3.2 baseline field, "derived" and "estimated"
  markers with tooltips, "not reported by Jellyfin" for missing data, artwork
  through the proxy, platform icon from `Client`, archived badge, terminate
  dialog with message, raw stream info modal for admins (redacted payload),
  header counts and estimated bandwidth, stream count in the browser tab title,
  live updates over SSE.
- **Implements:** S §3.1 `/welcome`, sign-in; S §3.2 all baseline rows (UI);
  S §8; S §6 "stream count in the browser tab title"; C15.
- **Acceptance tests:**
  - [x] Component test per field group with fixture data from M1.1, including
    a hostile device name and title rendered as text.
  - [x] `NotReported` rendered for every field absent in the fixture; never `0`.
  - [x] End-to-end (Playwright, against the binary and fake Jellyfin): setup,
    add server, a scripted play appears within one SSE event, stop dialog shows
    "stop requested".
- **Depends on:** M1.9, M1.10, M1.11.
- **Legacy:** components carried (M1.11); pages rebuilt.
- **Done with:** `web/src/pages` (`/welcome`, sign-in, activity),
  `web/src/components`, `web/src/api/activity.ts` (events), `test/e2e` and
  `web/e2e`, the `end-to-end` CI job. `GET /api/v1/activity` gained per-track
  video, audio and subtitle detail, speed and progress of a transcode, the live
  TV channel, the client version, the viewer's address (not for the `user`
  role), and the friendly name and archived mark. New:
  `GET /api/v1/activity/{id}/stream-info`, for administrators. The component
  fixtures are what that route answers for the M1.1 recordings
  (`web/src/test/fixtures/activity.json`, checked by a Go test); they hold no
  episode or music play and no named streams, so those field groups are tested
  with hand-written fixtures typed by the document.
- **Open:** no user avatar (S §3.2): it needs a Jellyfin endpoint for user
  pictures, which Tallyfin does not call yet. Nothing sets a friendly name or
  archives a user until M3. The platform icon is one of four drawn kinds,
  chosen from the client's name.

## 6. M2 History and statistics

Exit criteria: every S §3.3–3.5 baseline row and the M2 rows of Appendix B
delivered; daylight-saving bucket tests green; catalogue sync bounded by C19
tests.

### M2.1 Catalogue sync and automatic re-link (L)

- **Labels:** `area/ingest`
- **Delivers:** paced, incremental catalogue sync (`minDateLastSaved`, hourly;
  full weekly; 200-item pages; wait budget and breaker); `media_item`,
  `media_source`, `media_stream`; file sizes; recently-added poll (5 min);
  library item counts; automatic re-link of history when an item id changes
  (provider ids plus indices plus path; ambiguous matches listed for the admin);
  `POST /api/v1/libraries/{id}/resync`; removal marked only after a successful
  full sync (C20).
- **Implements:** A §2.8 catalogue, A §4.2, A §6.1 bulk jobs; B6, B27; C19, C20;
  S §3.6 media info, file sizes, delete media info cache, automatic fix match;
  S §3.4 library statistics, recently added; S §3.12 `get_library_media_info`,
  `delete_media_info_cache`, `get_recently_added`.
- **Acceptance tests:**
  - [x] `TestCatalogue_IncrementalRequestsOnlyChangedItems` (request count).
  - [x] `TestCatalogue_FailedPageNeverMarksRemoved`.
  - [x] `TestRelink_RenamedFileRepointsPlaysInOneTransaction`,
    `…AmbiguousMatchListedNotApplied`.
  - [x] Integration: full sync of the harness library on each image.
- **Depends on:** M1.4, M0.13.
- **Legacy:** none carried.
- **From M1.1:** on 12.x the catalogue query returns local extras; decide
  whether to drop items with `ExtraType`.
- **Done with (catalogue sync):** `internal/catalogue`. Items are read library
  by library, so each has its library without an `Ancestors` call. Items with
  `ExtraType` are dropped (L2). Only a completed full pass of a library marks
  its items removed. Library item counts are a query over `media_item`, written
  with the pages that show them (M2.8).
- **Done with (re-link):** the rule is in ARCHITECTURE.md 4.2.
- **Open:** an item is known to be removed only after a full pass, so history
  follows a rename up to a week later (at once after a library resync), and
  plays of the new item are separate until then. No re-link has been tried
  against a rename on a real Jellyfin.

### M2.2 Plays query API, grouping and history maintenance (L)

- **Labels:** `area/ingest`
- **Delivers:** `GET /api/v1/plays` with every filter of S §3.3, sort fields from
  a closed set, counted filter (P3), aggregation of grouped rows, footer totals;
  `GET /api/v1/plays/{id}` with streams and changes; `DELETE /api/v1/plays`
  (audited); grouping of resumed plays (L12, including Live TV grouping gated by
  V7) and `POST /api/v1/maintenance/regroup` as a job; data-scope hook in every
  query (filled in M3.5).
- **Implements:** L12; S §3.3; S §3.12 `get_history`, `get_stream_data`,
  `delete_history`, `regroup_history`; S §3.13 general settings for group
  history and regroup; C18; B31.
- **Acceptance tests:**
  - [x] L12: stop at 40 %, resume at 39.5 %, one group; watched previous play
    starts a new group.
  - [x] `TestPlays_EveryTautulliFilterHasEquivalent` (table of TT `get_history`
    parameters).
  - [x] `TestPlays_SortFieldOutsideClosedSetRefused`.
  - [x] `TestPlays_ScopeFilterBeforeLimit` (a `user` principal with 10 own rows
    among 1000 gets 10, not fewer).
  - [x] `TestRegroup_RecomputesWithCurrentSettings`.
- **Depends on:** M1.8.
- **Legacy:** none carried (legacy query code targeted the old schema).
- **Done with:** `internal/history` and `store.History`; the API is described in
  `openapi.json`. A deletion refuses nothing but leaves open plays. The
  data-scope hook is filled already: a `user` sees only linked users' plays.
- **Open:** filtering and sorting on a large history has not been measured; M2.3
  carries the query-plan test. Plays recorded before grouping have no group
  until `POST /api/v1/maintenance/regroup` is run.

### M2.3 Statistics query layer (L)

- **Labels:** `area/core`
- **Delivers:** `GET /api/v1/stats/home` (every card of S §3.4 with bounds),
  `/stats/series`, `/stats/top`, `/stats/concurrency`; per-library, per-user and
  per-item stats; concurrency (L16); local-time buckets with the account's IANA
  time zone and week start (L18).
- **Implements:** L16, L18; S §3.4, S §3.5; S §3.6 global stats and user stats;
  S §3.12 statistics commands and the stats commands of libraries, users, media.
- **Acceptance tests:**
  - [x] L16: most concurrent overall and per decision over a scripted day.
  - [x] L18: a play across a daylight-saving transition lands in the right hour
    and day in two time zones.
  - [x] `TestHomeStats_TopTVGroupedBySeriesIDNotTitle`.
  - [x] Query-plan test: each statistics query on a 1-million-play synthetic
    dataset finishes under the statement timeout.
- **Depends on:** M2.2.
- **Legacy:** carries `analytics` with changes (re-targeted to `play`; hour,
  weekday, client, resolution, codec dimensions; the daylight-saving tests).
- **Done with:** `internal/domain/stats`, `internal/statistics`,
  `store.History`; the API is described in `openapi.json`. The legacy package was
  not carried: buckets are calendar labels the database writes in the reader's
  time zone. No codec dimension: S §3.5 has no codec graph. Account preferences
  are read here and set in M2.10; the instance defaults are the settings
  `locale.time_zone` and `locale.week_start`.
- **Measured:** over all of a million plays the slowest queries (concurrency,
  picture sizes, rankings split by decision) take 8 to 10 s on a workstation.

### M2.4 History page and embedded history tables (M)

- **Labels:** `area/web`
- **Delivers:** the history page (columns, platform, watched quarters, grouped
  rows expanding, filters, current activity rows, footer totals, edit-mode
  delete), the stream info modal showing every stream segment, the reusable
  history table embedded in user, library and item pages and in graph
  drill-down.
- **Implements:** S §3.1 history page; S §3.3; S §3.5 click-through; S §8.
- **Acceptance tests:**
  - [x] Component tests per column with fixture plays; hostile title as text.
  - [x] End-to-end: filter by user and date range, expand a group, delete a row.
- **Depends on:** M2.2, M1.12.
- **Legacy:** components carried.
- **Done with:** `web/src/pages/History.tsx` and `HistoryTable`. No legacy
  component was carried. The watched icon fills by quarters of the item (a
  watched play is full); Tautulli quarters its watched threshold instead.
- **Moved:** the table is embedded in user, library and item pages by M2.7 to
  M2.9, which build those pages, and in graph drill-down by M2.6. The filter by
  user is a name until M2.7 lists users.

### M2.5 Home page (M)

- **Labels:** `area/web`
- **Delivers:** home page sections (activity, watch statistics, library
  statistics, recently added) with order and visibility settings and stat-card
  toggles.
- **Implements:** S §3.1 home page; S §3.4; S §3.13 homepage settings.
- **Acceptance tests:**
  - [x] Component tests per card; hidden section not requested from the API.
- **Depends on:** M2.3, M2.1.
- **Legacy:** none.
- **Done with:** `web/src/pages/Home.tsx`; the layout is the instance's, in the
  `home.*` settings, read through `GET /api/v1/home` and changed by an admin on
  the page. The activity section replaces the activity page. A hidden activity
  section still reads the open plays, which the tab title counts.

### M2.6 Graphs page (M)

- **Labels:** `area/web`
- **Delivers:** the three graph tabs with all thirteen graphs, time range, plays
  or duration, user filter, click-through to a history modal.
- **Implements:** S §3.1 graphs page; S §3.5.
- **Acceptance tests:**
  - [ ] Component tests per graph against fixture series; click opens the
    filtered history.
- **Depends on:** M2.3, M2.4.
- **Legacy:** none.

### M2.7 Users API and pages (L)

- **Labels:** `area/web`, `area/core`
- **Delivers:** `GET /api/v1/users` (table fields, names), user detail, stats,
  players, addresses (IP history as a query over `play`, subject to retention),
  `PATCH` (friendly name, keep history, guest-access flag, archive), delete,
  restore, purge (audited), archive with auto-unarchive; users page and user
  page tabs (profile, history, IP addresses); archived toggle.
- **Implements:** S §3.1 users pages; S §3.6 user rows; S §3.12 user commands
  except `get_user_logins` and `logout_user_session` (M3.1).
- **Acceptance tests:**
  - [ ] `TestUsers_KeepHistoryOffStopsRecording` (next scripted play not stored).
  - [ ] `TestUsers_PurgeAudited`, `…RestoreAfterDelete`.
  - [ ] `TestUsers_IPHistoryRespectsTruncation`.
  - [ ] End-to-end: edit a user, archive, unarchive on next play.
- **Depends on:** M2.2, M2.3, M2.4.
- **Legacy:** none carried (legacy user handlers targeted the old schema).

### M2.8 Libraries API and pages (L)

- **Labels:** `area/web`, `area/core`
- **Delivers:** `GET /api/v1/libraries` (table fields, names), library detail,
  stats, user stats, items (media info table), `PATCH` (keep history, archive),
  delete, restore, purge (audited); libraries page and library page tabs
  (profile, history, media info); never-watched and last-played views (S §6
  rank 12).
- **Implements:** S §3.1 library pages; S §3.6 library rows; S §3.12 library
  commands; S §6 rank 12.
- **Acceptance tests:**
  - [ ] `TestLibraries_CountsFromCatalogueMatchFixture`.
  - [ ] `TestLibraries_NeverWatchedExcludesItemsWithCountedPlays`.
  - [ ] End-to-end: library page tabs render with fixture data.
- **Depends on:** M2.1, M2.3, M2.4.
- **Legacy:** none.

### M2.9 Item info page and search (M)

- **Labels:** `area/web`
- **Delivers:** `GET /api/v1/items/{id}`, children, item stats and user stats;
  `GET /api/v1/search` over the local catalogue; the info page (metadata,
  children, stats, history) and the navigation search box; provider-id links
  built without lookups.
- **Implements:** S §3.1 info and search pages; S §3.12 media commands; S §6
  rank 13; C18 (search grammar), C22.
- **Acceptance tests:**
  - [ ] `FuzzSearchQuery` (C18 fuzzing of the search grammar).
  - [ ] `TestSearch_NeverCallsJellyfin` (fake request count zero).
- **Depends on:** M2.1, M2.3.
- **Legacy:** carries `search` with changes.

### M2.10 Settings, operations and logs pages (L)

- **Labels:** `area/web`
- **Delivers:** the settings page shell and tabs available so far (general:
  date and time formats, week start, ignore interval, watched mode and percents,
  group history, regroup, flush temporary sessions; servers; homepage; users and
  libraries refresh), per-account preferences (`GET /api/v1/me/preferences`),
  Help & Info (version, changelog link, redacted configuration table, scheduled
  tasks), the logs page (Tallyfin logs and sign-in log tabs) with
  `GET /api/v1/system/logs` and `/download`, the support page.
- **Implements:** S §3.1 logs, settings, support pages; S §3.10 download log;
  S §3.12 `get_date_formats`, `get_logs`, `download_log`; S §3.13 Help & Info
  and general rows; S §6 first day of week and date formats.
- **Acceptance tests:**
  - [ ] `TestLogsDownload_Redacted` (canary from M0.4 absent).
  - [ ] Component tests per settings tab; a settings change shows in the audit
    log as a key name.
- **Depends on:** M0.15, M1.11, M0.13.
- **Legacy:** carries `lang` and `webui` as is.

## 7. M3 Access

Exit criteria: every authentication method of A §3.2 works and can be disabled;
the security matrix covers every route for the `user` role with data-scope rows;
the C7 OpenID Connect checks and the C8 Jellyfin-credential limits are tested.

### M3.1 Accounts, roles, identities and sign-in method controls (M)

- **Labels:** `area/auth`
- **Delivers:** account management for admins (create, disable, role change,
  owner not demotable), the `identity(provider, subject)` model, linking
  Jellyfin users to accounts (the data scope of a `user`), per-method enable and
  hide switches, forced logout of an account's sessions, the sign-in history of
  linked accounts on the user page.
- **Implements:** A §3.2, 3.4 (roles, owner); A §4.1 `identity`; S §3.12
  `get_user_logins`, `logout_user_session`; S §3.13 allow form login; S §3.14
  forced logout; S §6 hide unused sign-in methods.
- **Acceptance tests:**
  - [ ] `TestAccounts_OwnerCannotBeDemoted`.
  - [ ] `TestAccounts_RoleChangeRevokesSessionsAndCapsTokens`.
  - [ ] `TestSignInMethods_DisabledMethodHiddenAndRefused`.
- **Depends on:** M0.9, M0.10, M2.7.
- **Legacy:** rewrites the identity model. Defect fixed: sign-in method and data
  scope were coupled.

### M3.2 OpenID Connect sign-in (L)

- **Labels:** `area/auth`, `security`
- **Delivers:** authorisation code flow with PKCE, `state` and `nonce`;
  discovery and token calls through an `oidc` upstream with `operator-service`
  policy; ID token signature, issuer, audience and expiry checks; identity
  (issuer, subject); role from a group claim mapping; optional automatic account
  creation as `user`.
- **Implements:** A §3.2; C7 (OIDC part), C4; S §1.1 decision 4; S §3.14 OIDC;
  S §6 rank 3.
- **Acceptance tests:**
  - [ ] Against a test identity provider (in-process fake and, in CI, a real
    open-source provider container): wrong `state`, replayed `nonce`, wrong
    issuer, wrong audience, expired token, bad signature, `alg: none` each
    refused.
  - [ ] `TestOIDC_DiscoveryThroughOutboundManager` (refused address policy
    blocks a hostile discovery URL).
  - [ ] `TestOIDC_GroupClaimMapsRole`.
- **Depends on:** M3.1, M0.6.
- **Legacy:** none (OIDC was not implemented in the legacy).

### M3.3 Trusted reverse-proxy header sign-in (M)

- **Labels:** `area/auth`, `security`
- **Delivers:** a configured identity header and optional groups header accepted
  only from `trusted_proxies` TCP peers; identity (proxy, header value); Host
  allowlist enforced in this mode.
- **Implements:** A §3.2; C10; S §3.14 trusted proxy header; S §6 rank 3.
- **Acceptance tests:**
  - [ ] `TestProxyAuth_HeaderFromUntrustedPeerIgnored`.
  - [ ] `TestProxyAuth_HostNotAllowlistedRefused`.
- **Depends on:** M3.1.
- **Legacy:** none.

### M3.4 Jellyfin-credential sign-in (M)

- **Labels:** `area/auth`, `security`
- **Delivers:** Quick Connect sign-in (preferred, no password through Tallyfin)
  and `AuthenticateByName`; Tallyfin's per-account and per-address limit applied
  before forwarding; the returned Jellyfin token logged out at once with
  `POST /Sessions/Logout`; identity (server SystemId, Jellyfin user id).
- **Implements:** A §2.8 sign-in row, A §3.2; C8 (Jellyfin part); S §3.14 Plex
  OAuth row; S §3.13 allow Plex admin login; S §6 rank 3.
- **Acceptance tests:**
  - [ ] `TestJellyfinSignIn_LimiterStopsBeforeForwarding` (fake sees no request
    past the limit, so Tallyfin cannot trigger Jellyfin's permanent lockout).
  - [ ] `TestJellyfinSignIn_TokenLoggedOutImmediately`.
  - [ ] `TestJellyfinSignIn_PasswordNeverLogged` (canary).
  - [ ] Integration: Quick Connect and `AuthenticateByName` on each image.
- **Depends on:** M3.1, M0.16. V6 informs the redactor test.
- **Legacy:** none.

### M3.5 Data scope for the `user` role (L)

- **Labels:** `area/auth`, `security`
- **Delivers:** the `user` data scope in the store layer, in SQL before `LIMIT`,
  for plays, statistics, users, libraries (per `Policy.EnabledFolders`), items,
  images, SSE events and exports; guest access flag effective; viewer role
  read-only everywhere.
- **Implements:** A §3.4 data scope; B31; C5, C6, C21 (self view); S §3.7;
  S §3.13 guest access; S §3.14 guest access row; S §3.6 edit user guest flag;
  THREAT_MODEL §8 self view.
- **Acceptance tests:**
  - [ ] Security matrix data-scope rows: for every read route, a `user` linked
    to Jellyfin user A sees no row of user B (two-user fixture), including
    statistics totals.
  - [ ] `TestScope_FilterAppliedBeforeLimit` per list endpoint.
  - [ ] `TestScope_LibraryNotInEnabledFoldersHidden`.
  - [ ] `TestSSE_UserReceivesOnlyOwnPlays`.
- **Depends on:** M3.1, M2.2, M2.3, M2.7, M2.8, M1.9, M1.10.
- **Legacy:** none carried. Defect class avoided: Streamystats#33 (non-admins
  read everyone's statistics).

### M3.6 Non-admin and guest views, anonymisation, public summary (L)

- **Labels:** `area/web`, `security`
- **Delivers:** the web app for `user` and `viewer` (navigation and actions per
  role, own history and statistics); anonymisation mode (stable pseudonyms for
  usernames, device names and addresses in interface, statistics and exports);
  the public summary page (aggregate and anonymised only, off by default).
- **Implements:** S §6 rank 5; THREAT_MODEL §8 anonymisation, public summary;
  C21; S §1.1 privacy defaults.
- **Acceptance tests:**
  - [ ] `TestAnonymise_PseudonymStableAcrossRequests`, `…AppliedToExports`.
  - [ ] `TestPublicSummary_OffByDefault`, `…NoPerUserRows`.
  - [ ] End-to-end per role: `user` cannot reach admin pages; `viewer` sees no
    mutating control.
- **Depends on:** M3.5.
- **Legacy:** none.

### M3.7 Web interface settings (M)

- **Labels:** `area/web`, `area/core`
- **Delivers:** HTTP root (sub-path), public URL, optional HTTPS with certificate
  and key (TLS 1.2 minimum), `frame-ancestors` allowlist, CORS allowlist (empty
  by default), trusted proxy CIDRs in the settings UI.
- **Implements:** A §3.7 (CORS); B43; S §3.11 CORS; S §3.13 web interface rows;
  S §3.14 minimum TLS; S §6 container hygiene (sub-path).
- **Acceptance tests:**
  - [ ] `TestSubPath_AllRoutesAndAssetsServedUnderPrefix`.
  - [ ] `TestTLS_Below12Refused`.
  - [ ] `TestCORS_EmptyAllowlistSendsNoHeaders`, `…PreflightWithCredentials`.
- **Depends on:** M0.7, M2.10.
- **Legacy:** none.

## 8. M4 Notifications

Exit criteria: every S §3.8 baseline row delivered; C15 tests per agent format;
fuzz targets for conditions and templates running.

### M4.1 Condition grammar (M)

- **Labels:** `security`
- **Delivers:** `internal/domain/notify` condition parser: parameter, operator,
  OR-ed values, numeric and string operators, `~` empty, logic strings such as
  `{1} and ({2} or {3})`; parsed into a tree stored as JSON; never evaluated as
  code.
- **Implements:** S §3.8 custom conditions; A §4.4 `notification_rule`; C23,
  C27 (condition parsing target).
- **Acceptance tests:**
  - [ ] Table ported from Tautulli's operator semantics (TT
    `notification_handler.py:234-331`), with attribution in the file header.
  - [ ] `FuzzParseConditionLogic`, `FuzzEvaluateConditions`.
- **Depends on:** M0.1.
- **Legacy:** rewrite (legacy `notify` was a stub).

### M4.2 Template renderer and parameter catalogue (M)

- **Labels:** `security`
- **Delivers:** `{param}` substitution with format specs, `!u` `!l` `!c`,
  slicing, media-type tags; templates parsed once, parameters inserted as values
  and never re-parsed; the parameter catalogue served at
  `GET /api/v1/notifications/parameters` (parameters without a Jellyfin source
  omitted); provider-id links without lookups.
- **Implements:** S §3.8 template parameters, text, links; S §3.12
  `get_notifier_parameters`; C15, C22, C27 (template rendering target).
- **Acceptance tests:**
  - [ ] `TestRender_ParameterValueContainingBracesNotExpanded`.
  - [ ] `FuzzRender`.
  - [ ] `TestCatalogue_NoPlexOnlyParameters`.
- **Depends on:** M4.1.
- **Legacy:** rewrite.

### M4.3 Notification events and gating (L)

- **Labels:** `area/ingest`
- **Delivers:** events from ingest (`on_play`, `on_stop` for counted plays,
  `on_pause`, `on_resume`, `on_change`, `on_watched` once per play,
  `on_concurrent`, `on_newdevice`), from connection state (`on_intdown` after
  the 60 s delay and "upgrading" label, `on_intup`, `on_tokenexpired` once on
  entering `CredentialRejected`), and from the recently-added poll (`on_created`
  with the 300 s grouping delay and season/show grouping,
  `POST /api/v1/maintenance/flush-recently-added`); behaviour gating
  (concurrent by streams or distinct addresses with IPv6 /64 and threshold 2,
  new device first time only, stop suppressed past watched unless consecutive,
  resume suppressed at 99 %, media-type gating); parameter snapshots.
- **Implements:** S §3.8 triggers and behaviour; S §3.12
  `delete_recently_added`; S §3.13 notification tab grouping; L9, L10, L14,
  L16; A §2.4 `CredentialRejected`, A §5.1.
- **Acceptance tests:**
  - [ ] One timeline test per trigger and per gating rule with Tautulli's
    defaults.
  - [ ] `TestOnWatched_FiresOnce`.
  - [ ] `TestOnTokenExpired_OncePerEntry`.
  - [ ] `TestOnCreated_GroupedAfterDelay`.
- **Depends on:** M1.8, M2.1, M4.2.
- **Legacy:** rewrite.

### M4.4 Delivery engine and log (M)

- **Labels:** `area/api-manager`
- **Delivers:** `notification_event` and `notification_delivery` backed by jobs,
  per-target concurrency and retries through the agent's upstream (5 attempts
  over 1 h), suppressed and failed states with typed outcomes, rendered bodies
  retained 30 days; agent CRUD with write-only secrets; test send and manual
  send skipping conditions; `POST /api/v1/notifications/agents/{id}/send`,
  `POST /api/v1/items/{id}/notify`; delivery log list and clear.
- **Implements:** A §4.4, A §2.1 notification defaults; S §3.8 delivery workers,
  log, test send, conditions skipped; S §3.12 notifier commands; THREAT_MODEL §8
  notification body retention; C2, C3, C19.
- **Acceptance tests:**
  - [ ] `TestDelivery_RetriesThroughOutboundThenFailsTyped`.
  - [ ] `TestDelivery_BodyPurgedAfter30DaysStatusKept`.
  - [ ] `TestAgents_SecretsWriteOnly` (contract).
  - [ ] `TestTestSend_SkipsConditions`.
- **Depends on:** M4.3, M0.13, M0.6.
- **Legacy:** rewrite.

### M4.5 Chat, push and webhook agents (L)

- **Labels:** `area/api-manager`, `security`
- **Delivers:** Discord, Slack (incoming webhook), Telegram, ntfy, Gotify,
  Pushover and Webhook (URL, method, JSON headers, JSON body) as `notify:<agent>`
  upstreams with `public` policy by default and opt-in `operator-service` for
  self-hosted targets; per-format escaping (Markdown, HTML); posters as
  attachments where supported, otherwise an expiring signed image URL (opt-in);
  multiple instances per agent.
- **Implements:** S §3.8 agents and posters; A §2.1, 2.2; C4, C15.
- **Acceptance tests:**
  - [ ] Per agent: request shape against a recorded provider fixture; hostile
    title escaped for that format.
  - [ ] `TestWebhook_LinkLocalRefusedUnderEveryPolicy`.
  - [ ] `TestDiscord_WebhookTokenRedactedInLogsAndDeliveries`.
  - [ ] `TestSignedImageURL_Expires`.
- **Depends on:** M4.4, M1.10.
- **Legacy:** rewrite.

### M4.6 Email agent (M)

- **Labels:** `area/api-manager`, `security`
- **Delivers:** SMTP through an `smtp` upstream dialled by the guarded dialer
  (STARTTLS or implicit TLS, TLS 1.2 minimum, app-password authentication),
  HTML through `html/template` with inline styles and CID posters, a plain-text
  part.
- **Implements:** S §3.8 email; A §2.1 (`smtp` kind); C4, C15.
- **Acceptance tests:**
  - [ ] Against an SMTP test server: TLS required, authentication, multipart
    structure, CID poster.
  - [ ] `TestEmail_HostileTitleEscaped`.
  - [ ] `TestSMTP_DialGoesThroughGuardedDialer`.
- **Depends on:** M4.4.
- **Legacy:** rewrite.

### M4.7 Browser agent (S)

- **Labels:** `area/web`
- **Delivers:** in-app notifications pushed over SSE with per-event
  authorisation; the web app shows them.
- **Implements:** S §3.8 browser agent, browser notifications.
- **Acceptance tests:**
  - [ ] `TestBrowserAgent_EventOnlyToAuthorisedSubscribers`.
  - [ ] Component test for the notification toast.
- **Depends on:** M4.4, M1.9.
- **Legacy:** none.

### M4.8 Notification UI and settings tab (L)

- **Labels:** `area/web`
- **Delivers:** agent list and editor (triggers, conditions builder, text per
  trigger with preview, user and library filters), test send, delivery log
  page and logs-page tab, notification settings (stop past watched, concurrent
  by address and threshold, new device first only, continued-session threshold,
  recently-added grouping and delay, server-down threshold).
- **Implements:** S §3.8 preview, log; S §3.13 notification tab rows.
- **Acceptance tests:**
  - [ ] Component tests for the conditions builder producing the M4.1 tree.
  - [ ] End-to-end: create a webhook agent pointed at a test receiver, trigger a
    play, see the delivery in the log.
- **Depends on:** M4.4, M4.5, M2.10.
- **Legacy:** none.

## 9. M5 Newsletters, imports and exports

Exit criteria: every S §3.9 and S §3.10 baseline row delivered; S §6 rank 11
importers working on fixture files and the harness; C26 fuzz targets running.

Not planned here: the **Tautulli database import** is **later** in S §3.10 and
S §3.12 (`import_database`); it needs a SCOPE.md change before it is scheduled.

### M5.1 Newsletter engine (L)

- **Labels:** `security`
- **Delivers:** recently-added newsletters per library selection, cron schedule
  (simple and custom), time frame, active flag; content for movies,
  shows/seasons/episodes, artists/albums, other video, with posters; templated
  subject, body and message with the newsletter parameters; the built-in
  template through `html/template` with inline styles for email; issues stored
  in PostgreSQL; delivery through SMTP settings or an existing email agent, HTML
  or link-only; preview, manual send, API send, issue log.
- **Implements:** S §3.9; S §3.12 newsletter commands; A §4.4; C15, C23 (no
  custom server-side templates, P4).
- **Acceptance tests:**
  - [ ] `TestNewsletter_HostileTitleEscapedInHTML`.
  - [ ] `TestNewsletter_ScheduleComputesNextRunInAccountTimeZone`.
  - [ ] `TestNewsletter_NoViewingDataInContent` (catalogue only, TB10).
- **Depends on:** M2.1, M4.6.
- **Legacy:** rewrite (legacy `newsletter` was a stub).

### M5.2 Hosted newsletter view (M)

- **Labels:** `security`
- **Delivers:** `/newsletter/<uuid>` with 128-bit random ids and auth modes none
  (documented as public), password (argon2id, rate-limited) and sign-in;
  `/newsletter_preview` for admins; images through the proxy.
- **Implements:** S §3.1 newsletter routes; S §3.9 self-hosted view; TB10.
- **Acceptance tests:**
  - [ ] `TestHostedNewsletter_PasswordModeRateLimited`.
  - [ ] `TestHostedNewsletter_UnknownIDIs404NoTimingDifference`.
- **Depends on:** M5.1.
- **Legacy:** none.

### M5.3 Newsletter UI and settings (M)

- **Labels:** `area/web`
- **Delivers:** newsletter list and editor, preview, send, issue log tab,
  newsletter settings (self-hosted newsletters, auth and password, inline
  styles).
- **Implements:** S §3.9 preview and log; S §3.13 newsletter settings.
- **Acceptance tests:**
  - [ ] End-to-end: create, preview, send to an SMTP test server, open hosted
    view.
- **Depends on:** M5.1, M5.2.
- **Legacy:** none.

### M5.4 Import framework and Jellystat backup import (L)

- **Labels:** `security`
- **Delivers:** imports as jobs with `import_run` status and redacted errors;
  upload size caps, streaming parsers, no archive extraction to paths, no
  filesystem paths from requests, timeouts; idempotent play ids so a re-import
  adds nothing; imported plays marked with their source and precision; the
  Jellystat backup file importer.
- **Implements:** S §6 rank 11; S §8 history before Tallyfin; A §4.4
  `import_run`; C17, C26, C27 (importer targets); TB9.
- **Also:** 2 concurrent per account on these routes (A §3.5, from M0.11).
- **Acceptance tests:**
  - [ ] `FuzzJellystatBackup`.
  - [ ] `TestImport_ReimportIsNoOp`.
  - [ ] `TestImport_OversizeUploadRefusedBeforeParsing`.
  - [ ] `TestImport_ArchiveEntryWithTraversalPathRefused`.
- **Depends on:** M2.1, M0.13.
- **Legacy:** carries `importer` with changes (runs as a job; remapped to the
  new schema; synthetic sample data only).

### M5.5 Playback Reporting import through read endpoints (M)

- **Labels:** `area/api-manager`
- **Delivers:** import of Playback Reporting plugin history through the
  plugin's read endpoints, called through the server's `jellyfin` upstream, and
  never through `submit_custom_query`; mapping limited to the plugin's fields
  (start, duration, user id, item id, item type, method, client, device), with
  everything else "not reported".
- **Implements:** S §6 rank 11; S §8; THREAT_MODEL §6 (Playback Reporting
  `submit_custom_query` executes arbitrary SQL); C4.
- **Acceptance tests:**
  - [ ] `TestPlaybackReporting_NeverCallsSubmitCustomQuery` (fake records paths).
  - [ ] Import of the V11 fixture yields the expected plays, idempotently.
- **Depends on:** M5.4. Gated by V11.
- **Legacy:** carries the Playback Reporting parser with changes. Defects fixed:
  a second outbound path built a bare `http.Client` and sent the Jellyfin key
  with no address policy; the import used `submit_custom_query`.

### M5.6 Activity-log backfill and `UserData` markers (M)

- **Labels:** `area/ingest`
- **Delivers:** backfill from the Jellyfin activity log (up to 30 days, start
  and stop only) as coarse imported plays; a `UserData` snapshot stored as
  "played before Tallyfin" markers, never as plays.
- **Implements:** S §6 rank 11; S §8 history before Tallyfin; A §2.8 activity
  log row.
- **Acceptance tests:**
  - [ ] `TestActivityLogBackfill_PairsStartAndStop` on V5 fixtures per version.
  - [ ] `TestUserDataMarkers_NotCountedAsPlays`.
- **Depends on:** M5.4. Gated by V5.
- **Legacy:** none.

### M5.7 History exports and subject export and erasure (M)

- **Labels:** `security`
- **Delivers:** history export to CSV (formula neutralisation) and JSON as a
  job, the exports table with download and delete, expiry; subject export and
  erasure for one Jellyfin user (plays, streams, raw payloads, addresses,
  participants) in one audited action.
- **Implements:** S §3.10 exports table; S §3.12 export commands; S §6 rank 17
  history export; THREAT_MODEL §8 subject export and erasure; C15 (CSV), C21.
- **Also:** 2 concurrent per account on these routes (A §3.5, from M0.11).
- **Acceptance tests:**
  - [ ] `TestCSV_FormulaCellsNeutralised`.
  - [ ] `TestErasure_RemovesEveryTableRow` (enumerates tables referencing
    `jellyfin_user`, so a new table without erasure fails).
  - [ ] `TestExport_UserScopeOnlyOwnPlays`.
- **Depends on:** M2.2, M3.5.
- **Legacy:** carries `csvsafe` as is.

### M5.8 Settings export and cache maintenance (S)

- **Labels:** `area/core`
- **Delivers:** `GET /api/v1/settings/export` without secrets;
  `POST /api/v1/maintenance/clear-cache` for all caches and expired exports.
- **Implements:** S §3.10 download config; S §3.12 `download_config`,
  `backup_config`, `delete_cache`; S §3.13 clear cache rows; C17.
- **Acceptance tests:**
  - [ ] `TestSettingsExport_NoSecretKeys` (canary).
  - [ ] `TestClearCache_RemovesFilesOnlyUnderCacheDir`.
- **Depends on:** M0.15, M5.7.
- **Legacy:** none.

## 10. M6 Packaging and release

Exit criteria: section 11 met on the release commit; `v0.1.0` tagged.

### M6.1 Published multi-arch images, signing and SBOM (L)

- **Labels:** `area/ci`, `security`
- **Delivers:** linux/amd64 and linux/arm64 images built natively (arm64 on
  GitHub's arm64 runners rather than emulation), digest-pinned bases, pushed to
  GHCR on tags only, `latest` only on releases; keyless signatures, SBOM and
  build provenance attached as attestations; verification instructions.
- **Implements:** A §8; S §1.1 decision 7; S §3.13 Docker image row; B38; C24,
  C25 (signing).
- **Acceptance tests:**
  - [ ] Release dry-run on a pre-release tag: both architectures pushed,
    signature and SBOM verify with the documented commands.
  - [ ] Container tests (M0.19) pass on both architectures.
- **Depends on:** M0.19.
- **Legacy:** carries the release workflow with changes.

### M6.2 All-in-one image (M)

- **Labels:** `area/ci`
- **Delivers:** one image with `tallyfin` and PostgreSQL, data in one volume,
  non-root, health check reflecting database state.
- **Implements:** A §8; S §1.1 decision 7; S §6 rank 15.
- **Acceptance tests:**
  - [ ] Boots to `/readyz`; restart keeps data; container tests pass.
- **Depends on:** M6.1.
- **Legacy:** none.

### M6.3 Helm chart (L)

- **Labels:** `area/ci`
- **Delivers:** deployment, service, standard `Ingress`, optional
  NetworkPolicy, backup CronJob (`pg_dump`), external or bundled PostgreSQL,
  the three-role database profile, secrets by reference, non-root, read-only
  root filesystem; chart lint, schema validation and an install test on a
  throwaway cluster in CI.
- **Implements:** A §8, A §6.4 role profile; S §1.1 decision 7; S §3.13
  backups row (chart job).
- **Acceptance tests:**
  - [ ] Chart install test passes with bundled and external PostgreSQL.
  - [ ] Rendered manifests contain no root container, no privileged init
    container, and only generic values.
- **Depends on:** M6.1.
- **Legacy:** carries chart templates with changes (generic values, standard
  `Ingress`, no root init container).

### M6.4 Static binaries and systemd unit (S)

- **Labels:** `area/ci`
- **Delivers:** `CGO_ENABLED=0` binaries for linux/amd64 and linux/arm64 (plus
  other targets the toolchain builds), checksums signed with the release, a
  systemd unit example with sandboxing options.
- **Implements:** A §8; S §1.1 decision 7; S §3.13 init scripts.
- **Acceptance tests:**
  - [ ] The binary starts under the example unit in a CI container with systemd
    and reaches `/readyz`.
- **Depends on:** M6.5.
- **Legacy:** none.

### M6.5 Release workflow (M)

- **Labels:** `area/ci`
- **Delivers:** tag-triggered workflow that reruns all gates, builds every
  artifact, generates release notes from merged pull requests, and publishes
  only when every job passes; pins that Dependabot does not update are checked
  against their upstream release.
- **Implements:** B35, B38; C25; CI.md "Not here yet" release row.
- **Acceptance tests:**
  - [ ] Dry-run on a pre-release tag produces every artifact and publishes
    nothing when one gate is forced to fail.
- **Depends on:** M6.1.
- **Legacy:** carries the release workflow with changes.

### M6.6 Upgrade path tests (M)

- **Labels:** `area/ci`, `area/ingest`
- **Delivers:** integration scenarios for Jellyfin upgrades under a running
  Tallyfin (10.11.11 → 12.0 → 12.4 and 10.11.11 → 12.4, with open plays); a
  Tallyfin restart with open plays; and the release-to-release migration test
  that, from `v0.1.0` on, installs the previous release, records plays,
  upgrades to the candidate and checks data.
- **Implements:** S §2 consequences (servers upgraded under Tallyfin); L8, L19;
  A §6.4.
- **Acceptance tests:**
  - [ ] Each upgrade scenario: plays open at the upgrade are closed with
    `server_restart`, no duplicate after reconnect, connection state passes
    through `Upgrading`.
  - [ ] The migration test harness runs against a synthetic "previous release"
    (the `v0.1.0` candidate itself) so it is exercised before the first release.
- **Depends on:** M1.8, M0.18.
- **Legacy:** none.

### M6.7 Backup and restore (M)

- **Labels:** `area/ci`
- **Delivers:** documented backup (`pg_dump` plus the keyring) and restore;
  CI scenario: dump, restore into a fresh PostgreSQL 16 and 18, start with the
  same keyring, check credentials decrypt, upstream probes succeed, play counts
  and a per-table checksum match; start with a wrong keyring and check it refuses
  with a clear error; `rekey` after restore.
- **Implements:** A §2.6 (keyring, `rekey`), A §6.4 (`db-check`); S §3.10
  ("use `pg_dump`"); S §3.13 backups row.
- **Acceptance tests:**
  - [ ] Restore scenario green on both PostgreSQL versions.
  - [ ] Wrong-keyring start exits non-zero with a message naming the key id.
- **Depends on:** M0.4, M0.3.
- **Legacy:** none.

### M6.8 Footprint measurement (M)

- **Labels:** `area/ci`
- **Delivers:** a CI benchmark that measures Tallyfin's resident memory at
  rest, as defined in section 11, and fails above the target.
- **Implements:** S §1.1 decision 1(b); A §1 footprint target.
- **Acceptance tests:**
  - [ ] Benchmark job publishes the measurement and fails at or above 256 MB.
- **Depends on:** M2.1, M1.8.
- **Legacy:** none.

### M6.9 Documentation (M)

- **Labels:** `documentation`
- **Delivers:** installation (Compose, all-in-one, Helm, binary), configuration
  reference generated from the config struct, reverse proxy and sub-path,
  OpenID Connect and proxy sign-in, Jellyfin API key creation and the supported
  versions, the accounting rules for
  users (from S §5), what Jellyfin cannot report (S §8), privacy controls,
  upgrade, backup and restore, security hardening and image verification,
  API and token scopes.
- **Implements:** S §3.1 support page targets; S §3.11 docs.
- **Acceptance tests:**
  - [ ] Link check passes; every configuration key appears in the reference
    (generated, so drift fails CI).
- **Depends on:** M6.1–M6.7.
- **Legacy:** none.

### M6.10 Release-candidate audit (M)

- **Labels:** `security`
- **Delivers:** a control-evidence table mapping C1–C27 and the privacy
  controls to the tests that verify them; a full-matrix integration run on the
  candidate; a review of open CodeQL, Scorecard and scanner findings; the
  Appendix B checklist ticked against shipped behaviour.
- **Implements:** THREAT_MODEL §7, §8; section 11.
- **Acceptance tests:**
  - [ ] Every control has at least one named, passing test in the table.
  - [ ] Every baseline row in Appendix B is shipped or the release is blocked.
- **Depends on:** every other item.
- **Legacy:** none.

## 11. Release-quality definition for v0.1.0

`v0.1.0` is tagged only when all of the following hold on the release commit.

**Scope**

1. Every SCOPE.md baseline row (285: 190 matrix rows and 95 API commands, see
   Appendix A) is shipped, and each has at least one automated test or, for
   pure presentation, a component test.
2. Every S §6 addition marked baseline and every THREAT_MODEL §8 privacy
   control is shipped (Appendix C).

**CI gates (all required on `main` and rerun by the release workflow)**

3. `lint`, `validate (Go)`, `validate (Go race)`, `validate (frontend)`,
   `Security Summary` (govulncheck, Gitleaks, image scan, frontend dependency
   audit), `Analyze (go)`, `Analyze (javascript-typescript)`,
   `dependency-review`, `integration (Jellyfin)` on every image, container
   tests on amd64 and arm64, licence check, fuzz smoke run.
4. No open critical or high finding in CodeQL, govulncheck, the image scan or
   the dependency audit, unless documented as not reachable with a dated
   justification in the release notes.

**Coverage** *(owner decision 4)*

5. Backend line coverage at least 80 % overall; `internal/domain/...` at least
   95 %; `internal/outbound` and `internal/inbound` at least 90 %; frontend at
   least 70 %; the existing Codecov patch gate (70 %) and per-flag no-drop gate
   (1 %) unchanged.
6. Every L-rule (L1–L19) has the scripted-timeline test SCOPE.md §5 names.

**Fuzzing**

7. Fuzz targets exist for snapshot decoding, condition parsing, template
   rendering, URL validation, the search grammar and each importer (C27), and
   the nightly fuzz run found no new crasher in the seven nights before the tag.

**Real-server verification**

8. Every V-item with a "Gates" entry is resolved: its fixture is merged for
   every version it names, or the gated rule is disabled by default and the
   limitation is documented in S §8 by pull request.
9. The integration run on the release commit is green on 10.11.11, 12.0
   and 12.4 at their pinned digests, and the floating `12` canary was green within
   the last seven days.
10. Recorded client fixtures exist for the web client and every other client
    the owner records (owner decision 3: web only); L13 tests pass on all of them.

**Footprint**

11. Tallyfin's resident memory at rest is under 256 MB, measured by M6.8 as
    follows: the release image on amd64, `GOMEMLIMIT` unset, connected to three
    fake Jellyfin servers each with a synthetic catalogue of 20 000 items, 50
    users and no active sessions; after the initial full catalogue sync and the
    users and libraries sync finish, the process sits idle for 10 minutes with
    the web app closed; `VmRSS` from `/proc/<pid>/status` is sampled every 10 s
    and the maximum is the measurement. PostgreSQL is outside the target and is
    reported separately. The run is repeated on arm64 and reported.

**Upgrade and restore**

12. M6.6 upgrade scenarios and M6.7 restore scenarios green on the release
    commit.

**Supply chain**

13. Images for amd64 and arm64 are signed, with SBOM and provenance
    attestations; binaries ship with signed checksums; verification commands in
    the documentation succeed against the published artifacts.

**Documentation**

14. M6.9 documents published; README status changed from pre-alpha; SECURITY.md
    names the supported version (`0.1.x`).

**Audit**

15. M6.10 control-evidence table complete with no control lacking a test.

## 12. Owner decisions

Recorded on 2026-12-02. Items 1, 2, 3, 5 and 10 were answered by the owner; the
others were proposed defaults the owner did not change.

1. **Tautulli database import** stays **later**, as in SCOPE.md (S §3.10,
   S §3.12 `import_database`). It is not part of v0.1.0.
2. **Playback Reporting import.** M5.5 uses read endpoints only; tallyfin never
   calls `submit_custom_query` (THREAT_MODEL §6). If V11 shows that no read
   endpoint returns per-play rows, M5.5 imports the plugin's exported backup
   file through the M5.4 framework instead.
3. **Recorded client fixtures (V2, V9)** come from the Jellyfin web client only,
   driven automatically in CI. Behaviour of other clients stays marked
   unverified in S §8 until someone records fixtures for them.
4. **Coverage thresholds** in section 11 item 5 are adopted as written.
5. **No pre-release tags.** Nothing is tagged before `v0.1.0`; every milestone
   is deployable from `main`.
6. **C25 timing.** The SBOM is generated on every CI image build from M0.19;
   image signing starts with publishing in M6.1.
7. **Integration images come from GHCR** (`ghcr.io/jellyfin/jellyfin`), pinned
   by digest, to avoid Docker Hub's anonymous pull limits on shared runners.
   M0.18 records the GHCR digests for the four tags in section 3.1.
8. **Minimum 10.10 patch.** Withdrawn: 10.10 support was dropped on
   2026-12-03 (SCOPE.md section 1.1, decision 2).
9. **Footprint workload** in section 11 item 11 (three servers, 20 000 items,
   50 users each) is adopted.
10. **Session cookie over plain http** (2026-12-03). A plain-http
    `TALLYFIN_PUBLIC_URL` gets a cookie without `Secure` or `__Host-`, with a
    warning at startup, so that LAN installations can sign in. `https`
    installations get the C7 cookie.

## Appendix A. Parity coverage by milestone

Generated from SCOPE.md at commit `97ba1fa`: every table row in section 3 whose
decision column is **baseline** (section 3.7 is prose and maps to M3.5). A row
counts in the milestone where its last contributing item lands.

| SCOPE section | M0 | M1 | M2 | M3 | M4 | M5 | M6 | Total |
|---|---|---|---|---|---|---|---|---|
| 3.1 |  | 2 | 13 | 1 |  | 1 |  | 17 |
| 3.2 |  | 24 |  |  |  |  |  | 24 |
| 3.3 |  |  | 11 |  |  |  |  | 11 |
| 3.4 |  |  | 14 |  |  |  |  | 14 |
| 3.5 |  |  | 13 |  |  |  |  | 13 |
| 3.6 |  | 1 | 13 | 1 |  |  |  | 15 |
| 3.8 |  |  |  |  | 36 |  |  | 36 |
| 3.9 |  |  |  |  |  | 8 |  | 8 |
| 3.10 |  |  | 1 |  |  | 2 |  | 3 |
| 3.11 | 3 |  |  | 1 |  |  |  | 4 |
| 3.12 | 5 | 14 | 48 | 3 | 11 | 14 |  | 95 |
| 3.13 | 10 | 8 | 4 | 6 | 3 | 2 | 2 | 35 |
| 3.14 | 4 |  |  | 6 |  |  |  | 10 |
| **Total** | **22** | **49** | **117** | **18** | **50** | **27** | **2** | **285** |

Baseline rows found: 285 (190 in the matrix sections, 95 in section 3.12). **Baseline rows not placed: none.**

## Appendix B. Baseline rows and their items

| SCOPE line | Section | Row | Items | Milestone |
|---|---|---|---|---|
| 145 | 3.1 | Home page (activity, watch stats, library stats, recently added) | M2.5 | M2 |
| 146 | 3.1 | Libraries page | M2.8 | M2 |
| 147 | 3.1 | Library page, tabs Profile, History, Media Info | M2.8 | M2 |
| 150 | 3.1 | Users page | M2.7 | M2 |
| 151 | 3.1 | User page, tabs Profile, History, IP Addresses | M2.7 | M2 |
| 152 | 3.1 | User page, tab Tautulli Logins | M2.7, M3.1 | M3 |
| 154 | 3.1 | History page | M2.4 | M2 |
| 155 | 3.1 | Graphs page (three tabs) | M2.6 | M2 |
| 157 | 3.1 | Logs page | M2.10 | M2 |
| 158 | 3.1 | Info page (media item: metadata, children, stats, history) | M2.9 | M2 |
| 159 | 3.1 | Search page and navigation search box | M2.9 | M2 |
| 160 | 3.1 | Settings page | M2.10 | M2 |
| 161 | 3.1 | Support page, FAQ link | M2.10 | M2 |
| 165 | 3.1 | Menu: show/hide archived toggle | M2.7, M2.8 | M2 |
| 166 | 3.1 | Admin login modal, Logout | M1.12 | M1 |
| 167 | 3.1 | `/welcome` setup wizard | M1.12 | M1 |
| 168 | 3.1 | `/newsletter/<uuid>`, `/newsletter_preview` | M5.2 | M5 |
| 181 | 3.2 | Header: stream count by direct play / direct stream / transcode | M1.7, M1.12 | M1 |
| 182 | 3.2 | Header: total bandwidth, LAN/WAN split | M1.7, M1.12 | M1 |
| 183 | 3.2 | Live refresh (`HOME_REFRESH_INTERVAL`, 10 s poll) | M1.9, M1.12 | M1 |
| 184 | 3.2 | Poster / backdrop artwork | M1.10, M1.12 | M1 |
| 186 | 3.2 | Platform icon | M1.12 | M1 |
| 187 | 3.2 | Terminate button with message | M1.9, M1.12 | M1 |
| 188 | 3.2 | Product, Player | M1.7, M1.12 | M1 |
| 190 | 3.2 | Stream bitrate | M1.7, M1.12 | M1 |
| 192 | 3.2 | Stream decision with transcode speed | M1.7, M1.12 | M1 |
| 194 | 3.2 | Container decision (direct / converting A to B) | M1.7, M1.12 | M1 |
| 195 | 3.2 | Video: decision, codec, resolution, source to stream | M1.7, M1.12 | M1 |
| 196 | 3.2 | Video: hardware-transcode flag | M1.7, M1.12 | M1 |
| 197 | 3.2 | Video: dynamic range | M1.7, M1.12 | M1 |
| 198 | 3.2 | Audio: decision, language, codec, channel layout | M1.7, M1.12 | M1 |
| 199 | 3.2 | Audio: Atmos | M1.7, M1.12 | M1 |
| 200 | 3.2 | Subtitle: decision (transcode / direct / burn / none), language, codec | M1.7, M1.12 | M1 |
| 201 | 3.2 | Location: LAN/WAN | M1.7, M1.12 | M1 |
| 202 | 3.2 | Location: IP address | M1.7, M1.12 | M1 |
| 206 | 3.2 | Progress: offset / duration, progress bar, "ends at" | M1.7, M1.12 | M1 |
| 207 | 3.2 | Transcoder progress bar | M1.7, M1.12 | M1 |
| 208 | 3.2 | Live TV bar, channel fields | M1.7, M1.12 | M1 |
| 209 | 3.2 | Metadata line: state icon, media type, titles, season/episode, year | M1.7, M1.12 | M1 |
| 210 | 3.2 | User avatar, friendly name, archived badge | M1.4, M1.12 | M1 |
| 211 | 3.2 | Raw stream info modal (admin) | M1.8, M1.12 | M1 |
| 217 | 3.3 | Columns: date, user, IP, product, player, title, started, paused, stopped, duration | M2.2, M2.4 | M2 |
| 218 | 3.3 | Column: platform | M2.2, M2.4 | M2 |
| 219 | 3.3 | Watched-status icon in quarters (TT `plexpy/datafactory.py:538-557`) | M2.2, M2.4 | M2 |
| 220 | 3.3 | Grouped rows expand to children (`reference_id`) | M2.2, M2.4 | M2 |
| 221 | 3.3 | Aggregation of grouped rows (TT `datafactory.py:284-296`) | M2.2, M2.4 | M2 |
| 222 | 3.3 | Filters: user, media type, decision, search, date range, library, item, parent, grandparent | M2.2, M2.4 | M2 |
| 223 | 3.3 | Current activity in history tables (`HISTORY_TABLE_ACTIVITY`) | M2.4 | M2 |
| 224 | 3.3 | Footer total and filtered duration | M2.2, M2.4 | M2 |
| 225 | 3.3 | Delete rows (edit mode) | M2.2, M2.4 | M2 |
| 226 | 3.3 | Stream info modal, source vs stream (TT `stream_data.html`) | M2.2, M2.4 | M2 |
| 228 | 3.3 | History table embedded in library, user, info pages and graph drill-down | M2.4 | M2 |
| 237 | 3.4 | Most Watched Movie (`top_movies`) | M2.3, M2.5 | M2 |
| 238 | 3.4 | Most Popular Movie (`popular_movies`, distinct users) | M2.3, M2.5 | M2 |
| 239 | 3.4 | Most Watched TV (`top_tv`) | M2.3, M2.5 | M2 |
| 240 | 3.4 | Most Popular TV (`popular_tv`) | M2.3, M2.5 | M2 |
| 241 | 3.4 | Most Listened to Artist (`top_music`) | M2.3, M2.5 | M2 |
| 242 | 3.4 | Most Popular Artist (`popular_music`) | M2.3, M2.5 | M2 |
| 243 | 3.4 | Last Watched (`last_watched`) | M2.3, M2.5 | M2 |
| 244 | 3.4 | Most Active Libraries (`top_libraries`) | M2.3, M2.5 | M2 |
| 245 | 3.4 | Most Active User (`top_users`) | M2.3, M2.5 | M2 |
| 246 | 3.4 | Most Active Platform (`top_platforms`) | M2.3, M2.5 | M2 |
| 247 | 3.4 | Most Concurrent Streams (`most_concurrent`, overall and by decision) | M2.3, M2.5 | M2 |
| 248 | 3.4 | Library Statistics cards (item counts per library) | M2.1, M2.5 | M2 |
| 249 | 3.4 | Recently Added (count up to 50, per media type) | M2.1, M2.5 | M2 |
| 250 | 3.4 | Stats API bounds (`before`, `after`, `stat_id`, `section_id`, `user_id`) | M2.3 | M2 |
| 259 | 3.5 | Daily play count by media type (`get_plays_by_date`) | M2.3, M2.6 | M2 |
| 260 | 3.5 | Plays by day of week | M2.3, M2.6 | M2 |
| 261 | 3.5 | Plays by hour of day | M2.3, M2.6 | M2 |
| 262 | 3.5 | Top 10 platforms | M2.3, M2.6 | M2 |
| 263 | 3.5 | Top 10 users | M2.3, M2.6 | M2 |
| 264 | 3.5 | Daily plays by stream type | M2.3, M2.6 | M2 |
| 265 | 3.5 | Daily concurrent streams by stream type, with maximum | M2.3, M2.6 | M2 |
| 266 | 3.5 | Plays by source resolution (top 10) | M2.3, M2.6 | M2 |
| 267 | 3.5 | Plays by stream resolution (top 10) | M2.3, M2.6 | M2 |
| 268 | 3.5 | Stream type by top 10 platforms | M2.3, M2.6 | M2 |
| 269 | 3.5 | Stream type by top 10 users | M2.3, M2.6 | M2 |
| 270 | 3.5 | Plays per month (default 12 months) | M2.3, M2.6 | M2 |
| 271 | 3.5 | Click a point to open a history modal for the bucket | M2.4, M2.6 | M2 |
| 277 | 3.6 | Libraries table columns (type, counts, last streamed, last played, plays, duration) | M2.8 | M2 |
| 278 | 3.6 | Library/user Global Stats (24 h, 7 d, 30 d, all time) | M2.3, M2.7, M2.8 | M2 |
| 279 | 3.6 | Library User Stats, user Player Stats, Recently Played | M2.3, M2.7, M2.8 | M2 |
| 280 | 3.6 | Media Info table (container, bitrate, codecs, resolution, frame rate, channels, file size, last played, plays) | M2.1, M2.8 | M2 |
| 281 | 3.6 | Calculate total file sizes (`GET_FILE_SIZES`) | M2.1, M2.8 | M2 |
| 282 | 3.6 | Delete media info cache | M2.1 | M2 |
| 283 | 3.6 | Users table: user, username, full name | M1.4, M2.7 | M2 |
| 285 | 3.6 | Users table: last streamed, last IP, last platform, last player, last played, plays, duration | M2.7 | M2 |
| 286 | 3.6 | Per-user IP history (first/last seen, last platform/player, plays) | M2.7 | M2 |
| 287 | 3.6 | Edit user: friendly name, keep history, allow guest access, archive | M2.7, M3.5 | M3 |
| 289 | 3.6 | Edit library: keep history, archive | M2.8 | M2 |
| 291 | 3.6 | Archive (hidden, still recording), auto-unarchive returning users | M2.7, M2.8 | M2 |
| 292 | 3.6 | Purge history; Delete (purge + stop recording); Restore | M2.7, M2.8 | M2 |
| 293 | 3.6 | Refresh users / libraries list (12 h, on startup, manual) | M1.4 | M1 |
| 294 | 3.6 | Fix match, automatic: re-key history when an item id changes | M2.1 | M2 |
| 314 | 3.8 | Browser | M4.7 | M4 |
| 315 | 3.8 | Discord | M4.5 | M4 |
| 316 | 3.8 | Email (SMTP) | M4.6 | M4 |
| 318 | 3.8 | Gotify | M4.5 | M4 |
| 327 | 3.8 | ntfy | M4.5 | M4 |
| 332 | 3.8 | Pushover | M4.5 | M4 |
| 334 | 3.8 | Slack | M4.5 | M4 |
| 335 | 3.8 | Telegram | M4.5 | M4 |
| 337 | 3.8 | Webhook (URL, method, JSON headers, JSON body) | M4.5 | M4 |
| 348 | 3.8 | `on_play` | M4.3 | M4 |
| 349 | 3.8 | `on_stop` | M4.3 | M4 |
| 350 | 3.8 | `on_pause` | M4.3 | M4 |
| 351 | 3.8 | `on_resume` | M4.3 | M4 |
| 353 | 3.8 | `on_change` (transcode decision changes) | M4.3 | M4 |
| 355 | 3.8 | `on_watched` | M4.3 | M4 |
| 357 | 3.8 | `on_concurrent` | M4.3 | M4 |
| 358 | 3.8 | `on_newdevice` | M4.3 | M4 |
| 359 | 3.8 | `on_created` (media added) | M4.3 | M4 |
| 360 | 3.8 | `on_intdown`, `on_intup` | M4.3 | M4 |
| 365 | 3.8 | `on_tokenexpired` | M4.3 | M4 |
| 371 | 3.8 | Concurrent gating by streams or distinct IPs, IPv6 /64, threshold 2 (TT `notification_handler.py:153-231`) | M4.3 | M4 |
| 372 | 3.8 | New-device "first time only" | M4.3 | M4 |
| 373 | 3.8 | Stop suppressed past watched percent unless consecutive; resume suppressed at 99 % | M4.3 | M4 |
| 374 | 3.8 | Media-type gating (movie, episode, clip, track) | M4.3 | M4 |
| 375 | 3.8 | Server-down delay 60 s | M4.3 | M4 |
| 378 | 3.8 | Custom conditions: parameter, operator, OR-ed values; numeric and string operators; `~` empty; logic string `{1} and ({2} or {3})` (TT `notification_handler.py:234-331`) | M4.1 | M4 |
| 379 | 3.8 | Conditions skipped on test and manual sends | M4.4 | M4 |
| 380 | 3.8 | Template parameters: Global, Stream Details, Source Metadata (TT `common.py` `NOTIFICATION_PARAMETERS`) | M4.2 | M4 |
| 383 | 3.8 | Text: `{param}` with format specs, `!u` `!l` `!c`, slicing, media-type tags | M4.2 | M4 |
| 385 | 3.8 | Text preview in the agent editor | M4.8 | M4 |
| 387 | 3.8 | Posters via self-hosted image URL | M1.10, M4.5 | M4 |
| 388 | 3.8 | Test send per agent, manual recently-added send, API `notify` | M4.4 | M4 |
| 389 | 3.8 | Notification log, viewable and clearable | M4.4, M4.8 | M4 |
| 390 | 3.8 | Delivery workers (`NOTIFICATION_THREADS`) | M4.4 | M4 |
| 391 | 3.8 | Browser notifications polled by the web app | M4.7 | M4 |
| 392 | 3.8 | Links to TheMovieDB, TVmaze, MusicBrainz, IMDb, TheTVDB in text | M4.2 | M4 |
| 398 | 3.9 | Recently Added newsletter with per-library inclusion | M5.1 | M5 |
| 399 | 3.9 | Cron schedule (simple / custom), time frame, active flag | M5.1 | M5 |
| 400 | 3.9 | Content: movies, shows/seasons/episodes, artists/albums, other video, with posters | M5.1 | M5 |
| 401 | 3.9 | Templated subject, body, message; 28 parameters | M5.1 | M5 |
| 402 | 3.9 | Built-in template, inline-styles option | M5.1 | M5 |
| 404 | 3.9 | Delivery through email config or an existing email agent; HTML or link-only | M5.1 | M5 |
| 407 | 3.9 | Self-hosted view `/newsletter/<uuid>` with auth none / password / login | M5.2 | M5 |
| 408 | 3.9 | Preview, manual send, API send, newsletter log | M5.1, M5.3 | M5 |
| 415 | 3.10 | Exports table with download and delete | M5.7 | M5 |
| 418 | 3.10 | Download config | M5.8 | M5 |
| 420 | 3.10 | Download Tautulli log | M2.10 | M2 |
| 432 | 3.11 | CORS preflight with credentials | M3.7 | M3 |
| 433 | 3.11 | Envelope `{response:{result,message,data}}` | M0.7, M0.8 | M0 |
| 434 | 3.11 | `API_ENABLED` toggle | M0.10 | M0 |
| 436 | 3.11 | `docs`, `docs_md` | M0.8 | M0 |
| 448 | 3.12 | `get_activity` | M1.9 | M1 |
| 449 | 3.12 | `terminate_session` | M1.9 | M1 |
| 450 | 3.12 | `get_history` | M2.2 | M2 |
| 451 | 3.12 | `get_stream_data` | M2.2 | M2 |
| 452 | 3.12 | `delete_history` | M2.2 | M2 |
| 453 | 3.12 | `regroup_history` | M2.2 | M2 |
| 454 | 3.12 | `delete_temp_sessions` | M1.9 | M1 |
| 455 | 3.12 | `delete_recently_added` | M4.3 | M4 |
| 461 | 3.12 | `get_home_stats` | M2.3 | M2 |
| 462 | 3.12 | `get_plays_by_date` | M2.3 | M2 |
| 463 | 3.12 | `get_plays_by_dayofweek` | M2.3 | M2 |
| 464 | 3.12 | `get_plays_by_hourofday` | M2.3 | M2 |
| 465 | 3.12 | `get_plays_per_month` | M2.3 | M2 |
| 466 | 3.12 | `get_plays_by_top_10_platforms` | M2.3 | M2 |
| 467 | 3.12 | `get_plays_by_top_10_users` | M2.3 | M2 |
| 468 | 3.12 | `get_plays_by_stream_type` | M2.3 | M2 |
| 469 | 3.12 | `get_concurrent_streams_by_stream_type` | M2.3 | M2 |
| 470 | 3.12 | `get_plays_by_source_resolution` | M2.3 | M2 |
| 471 | 3.12 | `get_plays_by_stream_resolution` | M2.3 | M2 |
| 472 | 3.12 | `get_stream_type_by_top_10_users` | M2.3 | M2 |
| 473 | 3.12 | `get_stream_type_by_top_10_platforms` | M2.3 | M2 |
| 479 | 3.12 | `get_libraries` | M2.8 | M2 |
| 480 | 3.12 | `get_libraries_table` | M2.8 | M2 |
| 481 | 3.12 | `get_library_names` | M2.8 | M2 |
| 482 | 3.12 | `get_library` | M2.8 | M2 |
| 483 | 3.12 | `get_library_watch_time_stats` | M2.3, M2.8 | M2 |
| 484 | 3.12 | `get_library_user_stats` | M2.3, M2.8 | M2 |
| 485 | 3.12 | `get_library_media_info` | M2.1, M2.8 | M2 |
| 488 | 3.12 | `edit_library` | M2.8 | M2 |
| 489 | 3.12 | `delete_library` | M2.8 | M2 |
| 490 | 3.12 | `undelete_library` | M2.8 | M2 |
| 491 | 3.12 | `delete_all_library_history` | M2.8 | M2 |
| 492 | 3.12 | `delete_media_info_cache` | M2.1 | M2 |
| 493 | 3.12 | `refresh_libraries_list` | M1.4 | M1 |
| 499 | 3.12 | `get_users` | M2.7 | M2 |
| 500 | 3.12 | `get_users_table` | M2.7 | M2 |
| 501 | 3.12 | `get_user_names` | M2.7 | M2 |
| 502 | 3.12 | `get_user` | M2.7 | M2 |
| 503 | 3.12 | `get_user_watch_time_stats` | M2.3, M2.7 | M2 |
| 504 | 3.12 | `get_user_player_stats` | M2.3, M2.7 | M2 |
| 505 | 3.12 | `get_user_ips` | M2.7 | M2 |
| 506 | 3.12 | `get_user_logins` | M3.1 | M3 |
| 507 | 3.12 | `logout_user_session` | M3.1 | M3 |
| 508 | 3.12 | `edit_user` | M2.7, M3.5 | M3 |
| 509 | 3.12 | `delete_user` | M2.7 | M2 |
| 510 | 3.12 | `undelete_user` | M2.7 | M2 |
| 511 | 3.12 | `delete_all_user_history` | M2.7 | M2 |
| 512 | 3.12 | `refresh_users_list` | M1.4 | M1 |
| 518 | 3.12 | `get_metadata` | M2.9 | M2 |
| 519 | 3.12 | `get_children_metadata` | M2.9 | M2 |
| 520 | 3.12 | `get_item_watch_time_stats` | M2.3, M2.9 | M2 |
| 521 | 3.12 | `get_item_user_stats` | M2.3, M2.9 | M2 |
| 522 | 3.12 | `get_recently_added` | M2.1 | M2 |
| 523 | 3.12 | `search` | M2.9 | M2 |
| 527 | 3.12 | `pms_image_proxy` | M1.10 | M1 |
| 535 | 3.12 | `get_notifiers` | M4.4 | M4 |
| 536 | 3.12 | `get_notifier_config` | M4.4 | M4 |
| 537 | 3.12 | `add_notifier_config` | M4.4 | M4 |
| 538 | 3.12 | `set_notifier_config` | M4.4 | M4 |
| 539 | 3.12 | `delete_notifier` | M4.4 | M4 |
| 540 | 3.12 | `get_notifier_parameters` | M4.2 | M4 |
| 541 | 3.12 | `notify` | M4.4 | M4 |
| 542 | 3.12 | `notify_recently_added` | M4.4 | M4 |
| 543 | 3.12 | `get_notification_log` | M4.4 | M4 |
| 544 | 3.12 | `delete_notification_log` | M4.4 | M4 |
| 545 | 3.12 | `get_newsletters` | M5.1 | M5 |
| 546 | 3.12 | `get_newsletter_config` | M5.1 | M5 |
| 547 | 3.12 | `add_newsletter_config` | M5.1 | M5 |
| 548 | 3.12 | `set_newsletter_config` | M5.1 | M5 |
| 549 | 3.12 | `delete_newsletter` | M5.1 | M5 |
| 550 | 3.12 | `notify_newsletter` | M5.1 | M5 |
| 551 | 3.12 | `get_newsletter_log` | M5.1 | M5 |
| 552 | 3.12 | `delete_newsletter_log` | M5.1 | M5 |
| 560 | 3.12 | `get_exports_table` | M5.7 | M5 |
| 561 | 3.12 | `download_export` | M5.7 | M5 |
| 562 | 3.12 | `delete_export` | M5.7 | M5 |
| 570 | 3.12 | `get_server_list` | M1.3 | M1 |
| 571 | 3.12 | `get_servers_info` | M1.3 | M1 |
| 572 | 3.12 | `get_server_identity` | M1.3 | M1 |
| 573 | 3.12 | `get_server_info` | M1.3 | M1 |
| 574 | 3.12 | `get_server_id` | M1.3 | M1 |
| 575 | 3.12 | `get_server_friendly_name` | M1.3 | M1 |
| 578 | 3.12 | `server_status` | M1.3 | M1 |
| 579 | 3.12 | `status` | M0.7 | M0 |
| 580 | 3.12 | `get_tautulli_info` | M0.7 | M0 |
| 584 | 3.12 | `get_settings` | M0.15 | M0 |
| 585 | 3.12 | `get_date_formats` | M2.10 | M2 |
| 588 | 3.12 | `get_logs` | M2.10 | M2 |
| 590 | 3.12 | `download_log` | M2.10 | M2 |
| 592 | 3.12 | `download_config` | M5.8 | M5 |
| 594 | 3.12 | `backup_config` | M5.8 | M5 |
| 596 | 3.12 | `delete_cache` | M5.8 | M5 |
| 597 | 3.12 | `delete_image_cache` | M1.10 | M1 |
| 600 | 3.12 | `docs` | M0.8 | M0 |
| 601 | 3.12 | `docs_md` | M0.8 | M0 |
| 618 | 3.13 | Help & Info: version, changelog, configuration table, scheduled tasks table | M2.10 | M2 |
| 620 | 3.13 | General: date format, time format, week starts Monday | M2.10 | M2 |
| 621 | 3.13 | General: ignore interval, watched percents, group history, regroup, flush temporary sessions | M2.2, M2.10 | M2 |
| 624 | 3.13 | General: debug logging | M0.14 | M0 |
| 625 | 3.13 | General: mask sensitive information in logs | M0.4 | M0 |
| 626 | 3.13 | General: mask usernames in logs | M0.14 | M0 |
| 627 | 3.13 | General: unmask IPs for failed logins (fail2ban, Tautulli#2092) | M0.9 | M0 |
| 629 | 3.13 | Homepage: section toggles, stat-card toggles, library cards | M2.5 | M2 |
| 630 | 3.13 | Homepage: activity refresh interval | M1.9 | M1 |
| 632 | 3.13 | Web Interface: HTTP port, public URL, HTTP root (sub-path) | M3.7 | M3 |
| 633 | 3.13 | Web Interface: HTTP proxy mode | M0.7 | M0 |
| 634 | 3.13 | Web Interface: allow frame option | M0.7, M3.7 | M3 |
| 635 | 3.13 | Web Interface: HTTPS with certificate and key | M3.7 | M3 |
| 637 | 3.13 | Web Interface: admin username/password | M0.9 | M0 |
| 638 | 3.13 | Web Interface: allow Plex admin login | M3.4 | M3 |
| 639 | 3.13 | Web Interface: allow Tautulli (form) login | M3.1 | M3 |
| 640 | 3.13 | Web Interface: guest access | M3.5 | M3 |
| 641 | 3.13 | Web Interface: enable API, API key | M0.10 | M0 |
| 642 | 3.13 | Plex Media Server tab: address, port, TLS, URL, verify, test | M1.3 | M1 |
| 643 | 3.13 | Plex server identifier, manual connection, Plex Web URL | M1.3 | M1 |
| 645 | 3.13 | Cache images | M1.10 | M1 |
| 647 | 3.13 | Users / libraries refresh interval, refresh on startup, auto-unarchive | M1.4 | M1 |
| 650 | 3.13 | Notifications tab: stop past watched, concurrent by IP, concurrent threshold, new device first only, continued-session threshold | M4.8 | M4 |
| 651 | 3.13 | Notifications tab: group recently added by season/show, delay, flush | M4.3, M4.8 | M4 |
| 652 | 3.13 | Notifications tab: server-down threshold | M4.8 | M4 |
| 654 | 3.13 | Notifications tab: self-hosted newsletters, newsletter auth and password, inline styles | M5.3 | M5 |
| 659 | 3.13 | Import & Backups: cache and export directories | M0.2 | M0 |
| 661 | 3.13 | Import & Backups: clear cache, clear image cache, clear exports | M5.8 | M5 |
| 663 | 3.13 | Scheduled tasks (TT `plexpy/__init__.py:432-505`) | M0.13 | M0 |
| 665 | 3.13 | Image proxy with cache and resize parameters | M1.10 | M1 |
| 666 | 3.13 | Logs: file logs, API log, websocket log | M0.14, M1.8 | M1 |
| 669 | 3.13 | Anonymous redirect for outbound links | M1.11 | M1 |
| 670 | 3.13 | Docker mount check | M0.7 | M0 |
| 671 | 3.13 | Packaging: Docker image | M6.1 | M6 |
| 673 | 3.13 | Packaging: init scripts | M6.4 | M6 |
| 679 | 3.14 | Admin username/password (PBKDF2) | M0.9 | M0 |
| 680 | 3.14 | Plex OAuth sign-in for admin and guests | M3.4 | M3 |
| 682 | 3.14 | JWT cookie, 60 min or 30 days, recorded server-side | M0.9 | M0 |
| 683 | 3.14 | Guest access limited to own data and shared libraries | M3.5 | M3 |
| 684 | 3.14 | Login rate limit 10 per 300 s per IP | M0.11 | M0 |
| 686 | 3.14 | CSRF token on POST/PUT/DELETE | M0.9 | M0 |
| 687 | 3.14 | Security headers, minimum TLS | M0.7, M3.7 | M3 |
| 688 | 3.14 | Forced logout of a user's sessions | M3.1 | M3 |
| 689 | 3.14 | OpenID Connect (not in Tautulli) | M3.2 | M3 |
| 690 | 3.14 | Trusted reverse-proxy header (not in Tautulli) | M3.3 | M3 |

## Appendix C. Baseline additions and privacy controls

| Source | Item | Work items | Milestone |
|---|---|---|---|
| S §6 rank 1 | Accurate plays and watch time | M1.5, M1.6, M1.7 | M1 |
| S §6 rank 2 | Kill a stream | M1.9, M1.12 | M1 |
| S §6 rank 3 | OpenID Connect and reverse-proxy sign-in | M3.2, M3.3 | M3 |
| S §6 rank 4 | Multi-server | M1.3 | M1 |
| S §6 rank 5 | Non-admin, guest, anonymised views; public summary page | M3.5, M3.6 | M3 |
| S §6 rank 6 | Low load on Jellyfin and the host | M0.6, M1.8, M2.1, M6.8 | M6 |
| S §6 rank 7 | Per-stream detail, transcode reasons, HW setting | M1.7 | M1 |
| S §6 rank 10 | Prometheus metrics with playback gauges | M0.14, M1.8 | M1 |
| S §6 rank 10 | Public API (OpenAPI, scoped tokens) | M0.8, M0.10 | M0 |
| S §6 rank 11 | History import (Playback Reporting, Jellystat, activity log, `UserData` markers) | M5.4, M5.5, M5.6 | M5 |
| S §6 rank 12 | Never-watched and last-played views | M2.8 | M2 |
| S §6 rank 13 | Per-item watch history | M2.9 | M2 |
| S §6 rank 15 | PostgreSQL; all-in-one image | M0.3, M6.2 | M6 |
| S §6 rank 16 | Exclusions and privacy switches | M1.4, M3.6, M0.13 | M3 |
| S §6 rank 17 | History export (CSV, JSON) | M5.7 | M5 |
| S §6 rank 17 | Live TV recording | M1.5, M1.7 (gated by V7) | M1 |
| S §6 rank 17 | Bandwidth estimates labelled | M1.7 | M1 |
| S §6 rank 17 | Translations framework | M1.11 | M1 |
| S §6 rank 17 | First day of week, date formats | M2.10 | M2 |
| S §6 | Stream count in the browser tab title | M1.12 | M1 |
| S §6 | Hide unused sign-in methods | M3.1 | M3 |
| S §6 | Container hygiene: UID/GID, `_FILE`, health check, sub-path | M0.2, M0.19, M3.7 | M3 |
| TM §8 | User exclusion | M1.4 | M1 |
| TM §8 | Library exclusion | M1.4 (gated by V10) | M1 |
| TM §8 | Anonymisation mode | M3.6 | M3 |
| TM §8 | IP retention (P5) | M0.13 | M0 |
| TM §8 | Raw payload retention | M0.13, M1.8 | M1 |
| TM §8 | Notification body retention | M4.4 | M4 |
| TM §8 | History retention | M0.13 | M0 |
| TM §8 | Self view | M3.5 | M3 |
| TM §8 | Public summary page | M3.6 | M3 |
| TM §8 | Subject export and erasure | M5.7 | M5 |
| TM §8 | No third parties | M0.6 (C22 test), M2.9, M4.2 | M4 |
| TM §8 | Log hygiene | M0.4, M0.9, M0.14 | M0 |

## Appendix D. Threat-model controls by work item

| Control | Lands in | Later extensions (same control, new feature) |
|---|---|---|
| C1 | M0.4, M0.16 | canary test extended per milestone |
| C2 | M0.4 | webhook patterns exercised in M4.5 |
| C3 | M0.15 | M1.3 (server credential), M4.4 (agents) |
| C4 | M0.1 (lint), M0.5, M0.6 | M1.10, M3.2, M4.5, M4.6, M5.5 |
| C5 | M0.8 | data-scope rows in M3.5 |
| C6 | M0.10 | — |
| C7 | M0.4, M0.9 | OpenID Connect checks in M3.2 |
| C8 | M0.9 | Jellyfin-credential limits in M3.4 |
| C9 | M0.11 | — |
| C10 | M0.7 | M3.3 |
| C11 | M0.5, M0.9, M0.10 | — |
| C12 | M0.9 | — |
| C13 | M0.8, M0.9 | — |
| C14 | M0.7 | — |
| C15 | M0.7 (CSP), M1.11 (React rules) | M1.12, M2.4, M4.5, M4.6, M5.1, M5.7 |
| C16 | M0.3, M0.12 | events added per feature |
| C17 | M0.15 | M5.4, M5.8 |
| C18 | M0.3 (timeout), M0.8 | M2.2 (closed sort set), M2.9 (search fuzz) |
| C19 | M0.6 (per-upstream limits), M0.17 (request counting) | ingest assertions in M1.8, catalogue in M2.1 — both before the features they bound can merge |
| C20 | M0.6 (outcomes) | L8 tests in M1.5, M1.8; sync in M1.4, M2.1 |
| C21 | M0.3, M0.13 | M1.4, M1.8, M3.5, M3.6, M5.7 |
| C22 | M0.6 | — |
| C23 | M0.1 | M4.1, M5.1 |
| C24 | M0.19 | M6.1, M6.2, M6.3 |
| C25 | M0.19, M0.20 | signing in M6.1 (owner decision 6) |
| C26 | — | M5.4 (no import surface exists before it) |
| C27 | M0.20, M0.5, M0.16 | M2.9, M4.1, M4.2, M5.4 |
