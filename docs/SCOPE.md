# Tallyfin scope

This document is the authority for what Tallyfin builds. A feature that is not
listed here as **baseline** is not built before the first release. Changing a
decision means changing this file by pull request.

Companion documents: [ARCHITECTURE.md](ARCHITECTURE.md) (how it is built) and
[THREAT_MODEL.md](THREAT_MODEL.md) (what it defends against).

## How to read this document

| Term | Meaning |
|---|---|
| **baseline** | Built before the first tagged release. |
| **later** | Wanted, not scheduled. Needs its own pull request to this file before work starts. |
| **excluded** | Not built. The reason is stated. Reopening it needs a change to this file. |
| Feasibility **yes** | Jellyfin's network API supplies the data or action directly. |
| Feasibility **partial** | Derivable, approximate, version-dependent, or client-cooperative. The limitation is stated. |
| Feasibility **no** | Jellyfin does not expose it to an outside observer. |

Evidence conventions:

- **TT** = Tautulli v2.19.1 (commit `bc3a31e`), paths relative to its source tree,
  e.g. TT `plexpy/activity_processor.py:219`.
- **JF** = Jellyfin 12.4 (tag `v12.4`), paths relative to its source tree, e.g.
  JF `Emby.Server.Implementations/Session/SessionManager.cs:481`. Other
  versions are named explicitly (JF 10.9.11, 10.10.7, 10.11.11).
- `Repo#N` is a GitHub issue, `Repo disc N` a GitHub discussion, `FB#N` a post on
  features.jellyfin.org. Numbers in parentheses are reactions or votes counted
  on 2026-12-02.
- "Fact" statements were read from source or fetched. Statements marked
  *(inference)* or *(proposed)* are recommendations, not observations.

## 1. Decisions

### 1.1 Scope decisions

Confirmed by the owner on 2026-12-02.

1. **Positioning against Tracearr.** Tallyfin differentiates on (a) accuracy of
   plays and watch time, with documented, tested rules (section 5); (b) small
   footprint: one binary plus PostgreSQL, no Redis or TimescaleDB, target well
   under 256 MB RAM at rest; (c) security record and least privilege; (d)
   privacy controls for the admin (anonymisation, exclusions). Jellyfin first;
   Emby and Plex excluded.
2. **Supported Jellyfin versions: 10.11 and 12.x.** 10.10 and older are
   excluded, because an API-key websocket cannot subscribe to `Sessions` there:
   10.9.11 `Jellyfin.Api/WebSocketListeners/SessionInfoWebSocketListener.cs:82`
   dereferences `AuthorizationInfo.User`, which is null for an API key (read from
   source), and 10.10.7 still does so before its `IsApiKey` exemption (verified
   against the image, M0.18). An administrator *user* token might subscribe on
   those versions, so the exclusion is a choice to support one credential type
   and one way of ingesting plays. 10.10 was in scope until 2026-12-03. The
   connection test refuses an older server.
3. **Ingestion: websocket first, slow reconcile poll.** Subscribe to `Sessions`
   over the websocket; reconcile with `GET /Sessions` at a slow interval
   (default 60 s, floor 30 s); never a fast poll. Tallyfin synthesises its own
   play-instance key, because Jellyfin's `Session.Id` is per client and device
   (and, from 12.0, user), not per play, and its derivation changed in 12.0.
4. **Baseline beyond Tautulli:** multi-server; OpenID Connect sign-in; trusted
   reverse-proxy header sign-in; Jellyfin-credential sign-in; non-admin and
   guest views. Tautulli lacks or declined some of these; user demand ranks them
   in the top five (section 6).
5. **Stream termination and messaging are baseline**, documented as
   client-cooperative: Jellyfin returns 204 even when nothing is delivered.
6. **Later:** geolocation, only from a locally downloaded database (no
   per-request third-party lookup); account-sharing detection.
7. **Deployment:** Docker Compose baseline with an all-in-one option; Helm
   chart; multi-arch images including arm64; single static binary for
   non-Docker installs.

Also confirmed on 2026-12-02:

- **P1.** Default watched rule follows each Jellyfin server's own resume
  thresholds, except for tracks, which need half their runtime; a fixed-percent
  mode reproduces Tautulli (rule L9).
- **P2.** The Jellyfin credential is an API key, not an administrator user token
  (ARCHITECTURE.md, "Jellyfin credential").
- **P3.** Plays shorter than the minimum are kept and flagged, not dropped as
  Tautulli does (rule L10).
- **P4.** The Script notification agent, notification-text `eval`, custom
  server-side newsletter templates and self-update are excluded, because each is
  code execution inside a process that holds a Jellyfin administrator credential.
- **P5.** Client IP addresses are kept in full for 90 days, then truncated to
  /24 (IPv4) and /48 (IPv6) (THREAT_MODEL.md, privacy controls).
- **Privacy defaults.** Anonymisation mode is off by default; history
  retention is unlimited by default, with a configurable age limit.

### 1.2 Founding decisions

- Goal: the Tautulli equivalent for Jellyfin. Baseline is feature parity with
  Tautulli for everything Jellyfin's API can support.
- A built-in API manager: one policy layer for every outbound call (Jellyfin
  servers, notification targets, any other upstream) and every inbound access
  (tokens, scopes, rate limits).
- Security designed in from the first commit.
- GPL-3.0. Tautulli (GPL-3.0) logic may be ported with attribution. Jellyfin
  (GPL-2.0) code is never copied; only its network API is consumed. The
  retired legacy Tallyfin implementation (same sole author, not public) may be
  carried.
- Go backend, PostgreSQL, React web app. Test-driven development and clean code
  for all code ([CLAUDE.md](../CLAUDE.md)).
- A separate service observing Jellyfin over HTTP and websocket; not a Jellyfin
  plugin.

Licensing of neighbouring projects *(fact, from their repositories)*: Tracearr is
AGPL-3.0, Jellystat MIT, Streamystats has no LICENSE file (`package.json` says
MIT). Tallyfin copies code from none of them.

## 2. Supported Jellyfin versions

| Fact | 10.11 | 12.x |
|---|---|---|
| `SessionsStart` with an API key | allowed | allowed |
| `minDateLastSaved` with an API key (observed) | ignored | filters |
| `Session.Id` derivation | MD5(client + device) | MD5(client + device + user) (JF `SessionManager.cs:481`) |
| Version string | `10.11.z` | `12.y.0`; never assume a leading `10.` |
| `Authorization: MediaBrowser Token=` | accepted | accepted |
| Legacy auth (`X-Emby-Token`, `?api_key=`) | flag, default on | flag, default off |
| `/MediaSegments/{itemId}` (intro, credits) | present | present |
| `ActivityLogEntryStart` for API keys; each push is an empty list (observed) | allowed | allowed |

Consequences:

- Tallyfin sends only `Authorization: MediaBrowser Client=…, Device=…,
  DeviceId=…, Version=…, Token=…`, on HTTP and on the websocket handshake. It
  never puts the credential in a URL.
- 12.0 can be reached from any 10.11.x (Jellyfin 12.0 release notes), so
  10.11 servers will be upgraded under a running Tallyfin.
  A starting server, and a migrating one for minutes to hours, answers 503 with
  a startup page, and for a moment `/System/Info/Public` answers 200 with
  `startupWizardCompleted: false`; a websocket can be accepted before any other
  call works (observed on restarts and on upgrades to 12.0 and 12.4). Tallyfin
  treats a server whose public information says any of these as "server
  upgrading", not as "all sessions ended" (rule L8). A server whose setup wizard
  was never run is reported the same way.
- Version detection uses `GET /System/Info/Public` (unauthenticated): `Version`,
  `Id` (the server's persistent SystemId, used as the server identity).

## 3. Parity matrix

One row per Tautulli feature. Feasibility cites the Jellyfin endpoint, websocket
message or limitation. "Own history" means Tallyfin computes it from plays it
recorded, which needs no Jellyfin support.

### 3.1 Navigation and pages

Every entry of Tautulli's top navigation, menu and routes (TT
`data/interfaces/default/base.html`).

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Home page (activity, watch stats, library stats, recently added) | yes: sections 3.2, 3.4 | baseline | Section order and visibility configurable, as `HOME_SECTIONS`. |
| Libraries page | yes: `GET /Library/VirtualFolders` | baseline | Per server; libraries of all servers in one table with a server column. |
| Library page, tabs Profile, History, Media Info | yes: section 3.6 | baseline | |
| Library page, tabs Collections, Playlists | partial: `GET /Items?includeItemTypes=BoxSet` / `Playlist`; playlists need a `userId` | later | No demand found in sources. |
| Library page, tab Export | partial: section 3.10 | later | Metadata exporter is later. |
| Users page | yes: `GET /Users` | baseline | |
| User page, tabs Profile, History, IP Addresses | yes: own history, `SessionInfoDto.RemoteEndPoint` | baseline | IP retention per THREAT_MODEL.md. |
| User page, tab Tautulli Logins | yes: Tallyfin's own audit log | baseline | Sign-ins of the Tallyfin account linked to that Jellyfin user. |
| User page, tabs Playlists, Export | partial: playlists per user via `GET /Items?userId=` | later | |
| History page | yes: own history | baseline | Section 3.3. |
| Graphs page (three tabs) | yes: own history | baseline | Section 3.5. |
| Synced Items page (`/sync`) | no: Jellyfin has no sync-item state; only `UserDownloadingContent` activity-log entries | excluded | Plex-only concept. A downloads log from the activity log is later. |
| Logs page | partial: per tab, section 3.13 | baseline | Tallyfin logs, notification log, newsletter log, sign-in log; Plex log tabs excluded. |
| Info page (media item: metadata, children, stats, history) | yes: `GET /Items/{itemId}`, `GET /Items?parentId=`; own history | baseline | |
| Search page and navigation search box | yes: local catalogue (section 3.6) | baseline | Searches Tallyfin's catalogue, not a live Jellyfin query per keystroke. |
| Settings page | n/a | baseline | Tabs mapped in section 3.13. |
| Support page, FAQ link | n/a | baseline | Static links to documentation and issue tracker. |
| Donate modal | n/a | excluded | No donation prompt in the product. |
| Menu: Restart, Shutdown | n/a | excluded | The process supervisor (container runtime, systemd) owns the process; settings apply without restart. |
| Menu: Update | n/a | excluded | No self-update (P4). Release-available notice is later. |
| Menu: show/hide archived toggle | n/a | baseline | |
| Admin login modal, Logout | n/a | baseline | Sign-in page with the methods enabled (section 3.14). |
| `/welcome` setup wizard | n/a | baseline | First-run setup: owner account, then first server. |
| `/newsletter/<uuid>`, `/newsletter_preview` | n/a | baseline | Section 3.9. |
| Shutdown/restart page | n/a | excluded | Follows from Restart/Shutdown exclusion. |
| Update-metadata page (fix match) | partial: section 3.6 | later | Automatic re-link is baseline; the manual page is later. |
| XML shortcut | no: Plex XML | excluded | Plex-only. |

### 3.2 Activity

Source for every row: the `Sessions` websocket message and `GET /Sessions`, which
return `SessionInfoDto` (JF `MediaBrowser.Model/Dto/SessionInfoDto.cs`). An API
key sees all sessions (JF `SessionManager.cs:2081-2181`).

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Header: stream count by direct play / direct stream / transcode | yes: `PlayState.PlayMethod` (`DirectPlay`, `DirectStream`, `Transcode`) | baseline | |
| Header: total bandwidth, LAN/WAN split | partial: no measured throughput; estimate from `TranscodingInfo.Bitrate` or source bitrate; LAN/WAN derived (below) | baseline | Labelled "estimated" (section 8). |
| Live refresh (`HOME_REFRESH_INTERVAL`, 10 s poll) | yes: server push | baseline | Browser receives Server-Sent Events; no browser polling. |
| Poster / backdrop artwork | yes: `GET /Items/{itemId}/Images/{type}?tag=` through Tallyfin's image proxy | baseline | |
| Video preview thumbnails (BIF) | not checked: Jellyfin trickplay images exist; endpoint not examined | later | |
| Platform icon | partial: `Client`, `DeviceType` (no separate platform/OS field) | baseline | Icon mapped from `Client`. |
| Terminate button with message | partial: `POST /Sessions/{id}/Playing/Stop`, `POST /Sessions/{id}/Message`; client-cooperative, 204 even if undelivered (JF `SessionManager.cs:1325`) | baseline | Decision 5. UI shows "stop requested" and then whether the next snapshot still shows the play. |
| Product, Player | yes: `Client`, `ApplicationVersion`, `DeviceName` | baseline | |
| Quality profile name | no: Plex profile names | excluded | Bitrate is shown instead. |
| Stream bitrate | partial: `TranscodingInfo.Bitrate` (transcode output or target) or `MediaStream.BitRate` | baseline | Source of the number is labelled. |
| Optimized version, Synced version | no: Plex features | excluded | |
| Stream decision with transcode speed | partial: `PlayMethod`; speed = `TranscodingInfo.Framerate` / source frame rate | baseline | Speed labelled "derived". |
| "Throttled" | no: no throttle flag in `TranscodingInfo` | excluded | Section 8. |
| Container decision (direct / converting A to B) | yes: `NowPlayingItem.Container` vs `TranscodingInfo.Container` | baseline | |
| Video: decision, codec, resolution, source to stream | yes: `MediaStreams[]` (source) and `TranscodingInfo` `VideoCodec`, `Width`, `Height`, `IsVideoDirect` | baseline | |
| Video: hardware-transcode flag | partial: `TranscodingInfo.HardwareAccelerationType` is the server-wide setting, not per stream (JF `TranscodeManager.cs:323`) | baseline | Shown as "server HW setting: vaapi", never as "hardware transcode". |
| Video: dynamic range | partial: source `VideoRangeType` yes; delivered range not reported | baseline | Delivered range shown only when the video is direct. |
| Audio: decision, language, codec, channel layout | yes: `MediaStreams[]` at `PlayState.AudioStreamIndex`; `TranscodingInfo.AudioCodec`, `AudioChannels`, `IsAudioDirect` | baseline | |
| Audio: Atmos | partial: source `AudioSpatialFormat`; delivered not reported | baseline | |
| Subtitle: decision (transcode / direct / burn / none), language, codec | partial: selected track at `PlayState.SubtitleStreamIndex` yes; burn-in derivable from `TranscodeReasons` containing `SubtitleCodecNotSupported` with `IsVideoDirect=false`; `DeliveryMethod` not reliably set per session | baseline | Decision labelled "derived" when inferred. |
| Location: LAN/WAN | partial: classify `RemoteEndPoint` against the server's `LocalNetworkSubnets` (`GET /System/Configuration/network`) or the RFC 1918 fallback (JF `src/Jellyfin.Networking/Manager/NetworkManager.cs:316-345`) | baseline | Wrong behind a proxy not in Jellyfin's `KnownProxies`; Tallyfin shows "unknown" with a warning when three or more users play from one private address at once; a play keeps "unknown" after the others leave. The fallback is what Jellyfin 10.11 uses: loopback, RFC 1918, `fc00::/7` and `fec0::/10`. |
| Location: IP address | yes: `RemoteEndPoint` (no port) | baseline | |
| Location: secure-connection lock | no: HTTPS use not recorded per session | excluded | Section 8. |
| Location: relay indicator | no: no relay concept | excluded | Plex-only. |
| Location: geolocation modal | partial: needs a local database | later | Decision 6. |
| Progress: offset / duration, progress bar, "ends at" | yes: `PlayState.PositionTicks`, `NowPlayingItem.RunTimeTicks` | baseline | Position is server-extrapolated between check-ins (JF `SessionManager.cs:903`); see L8. |
| Transcoder progress bar | partial: `TranscodingInfo.CompletionPercentage` | baseline | |
| Live TV bar, channel fields | partial: `NowPlayingItem` of type `TvChannel`; its `Name` and `ChannelNumber` are the channel, `CurrentProgram` the programme (with `ChannelName`); no `RunTimeTicks` on the item; `PlayState.LiveStreamId` is set | baseline | Observed with an M3U tuner and XMLTV guide on 10.11, 12.0 and 12.4. |
| Metadata line: state icon, media type, titles, season/episode, year | yes: `PlayState.IsPaused`, `NowPlayingItem` `Type`, `SeriesName`, `ParentIndexNumber`, `IndexNumber`, `ProductionYear` | baseline | |
| User avatar, friendly name, archived badge | yes: `UserId`, `UserName`, `UserPrimaryImageTag` | baseline | |
| Raw stream info modal (admin) | yes: retained raw payload | baseline | Redacted (ARCHITECTURE.md, raw payloads). |

### 3.3 History

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Columns: date, user, IP, product, player, title, started, paused, stopped, duration | yes: own history | baseline | |
| Column: platform | partial: `DeviceType` and `Client` only | baseline | |
| Watched-status icon in quarters (TT `plexpy/datafactory.py:538-557`) | yes: own history | baseline | Uses rule L9 percent. |
| Grouped rows expand to children (`reference_id`) | yes: own history | baseline | Rule L12. |
| Aggregation of grouped rows (TT `datafactory.py:284-296`) | yes | baseline | Same formulas; duration = sum of play time. |
| Filters: user, media type, decision, search, date range, library, item, parent, grandparent | yes | baseline | Every TT `get_history` filter (TT `webserve.py:1975-2000`) has an equivalent. |
| Current activity in history tables (`HISTORY_TABLE_ACTIVITY`) | yes | baseline | |
| Footer total and filtered duration | yes | baseline | |
| Delete rows (edit mode) | yes | baseline | Audited. |
| Stream info modal, source vs stream (TT `stream_data.html`) | yes: per-stream child records | baseline | Shows every stream segment when streams changed during the play. |
| IP address modal with geolocation and whois | partial: geolocation later; whois needs a third-party query | later | Whois excluded (sends user IPs to a third party); geolocation later. |
| History table embedded in library, user, info pages and graph drill-down | yes | baseline | |

### 3.4 Home statistics

All cards are computed from own history (TT `datafactory.py:635-1374`): defaults
30 days, 10 rows, metric plays or duration, grouping per setting.

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Most Watched Movie (`top_movies`) | yes | baseline | |
| Most Popular Movie (`popular_movies`, distinct users) | yes | baseline | |
| Most Watched TV (`top_tv`) | yes | baseline | Grouped by `SeriesId`, not title. |
| Most Popular TV (`popular_tv`) | yes | baseline | |
| Most Listened to Artist (`top_music`) | yes: `AlbumArtist`, `ArtistItems` | baseline | |
| Most Popular Artist (`popular_music`) | yes | baseline | |
| Last Watched (`last_watched`) | yes | baseline | Rule L9. |
| Most Active Libraries (`top_libraries`) | yes | baseline | |
| Most Active User (`top_users`) | yes | baseline | |
| Most Active Platform (`top_platforms`) | partial: `Client` stands in for platform | baseline | |
| Most Concurrent Streams (`most_concurrent`, overall and by decision) | yes | baseline | Rule L16. |
| Library Statistics cards (item counts per library) | yes: `GET /Items?parentId=…&includeItemTypes=…&limit=0` | baseline | |
| Recently Added (count up to 50, per media type) | yes: `GET /Items?sortBy=DateCreated&sortOrder=Descending` | baseline | `DateCreated` can be reset by re-adds and by the 12.0 upgrade scan. |
| Stats API bounds (`before`, `after`, `stat_id`, `section_id`, `user_id`) | yes | baseline | |

### 3.5 Graphs

All from own history (TT `plexpy/graphs.py`): time range, Y axis plays or
duration, user filter, grouping, day/hour buckets in local time.

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Daily play count by media type (`get_plays_by_date`) | yes | baseline | |
| Plays by day of week | yes | baseline | Week start configurable. |
| Plays by hour of day | yes | baseline | |
| Top 10 platforms | partial: `Client` | baseline | |
| Top 10 users | yes | baseline | |
| Daily plays by stream type | yes | baseline | |
| Daily concurrent streams by stream type, with maximum | yes | baseline | |
| Plays by source resolution (top 10) | yes: source video stream | baseline | |
| Plays by stream resolution (top 10) | yes: delivered `TranscodingInfo.Width/Height` or source when direct | baseline | |
| Stream type by top 10 platforms | yes | baseline | |
| Stream type by top 10 users | yes | baseline | |
| Plays per month (default 12 months) | yes | baseline | |
| Click a point to open a history modal for the bucket | yes | baseline | |

### 3.6 Libraries, users and catalogue

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Libraries table columns (type, counts, last streamed, last played, plays, duration) | yes: `GET /Library/VirtualFolders` (`CollectionType`), counts by `GET /Items`, own history | baseline | |
| Library/user Global Stats (24 h, 7 d, 30 d, all time) | yes | baseline | |
| Library User Stats, user Player Stats, Recently Played | yes | baseline | |
| Media Info table (container, bitrate, codecs, resolution, frame rate, channels, file size, last played, plays) | yes: `GET /Items?parentId=&fields=MediaSources,MediaStreams` paged | baseline | Catalogue sync, incremental by `minDateLastSaved`. |
| Calculate total file sizes (`GET_FILE_SIZES`) | yes: `MediaSources[].Size` | baseline | |
| Delete media info cache | yes | baseline | Forces a full catalogue resync. |
| Users table: user, username, full name | partial: `Name` only; no full name | baseline | |
| Users table: email | no: `UserDto` has no email | excluded | An admin-entered address for newsletters is a separate field. |
| Users table: last streamed, last IP, last platform, last player, last played, plays, duration | yes: own history | baseline | |
| Per-user IP history (first/last seen, last platform/player, plays) | yes: own history | baseline | Subject to IP retention. |
| Edit user: friendly name, keep history, allow guest access, archive | yes: local settings | baseline | "Keep history = off" means not recorded at all (privacy controls). |
| Edit user: custom profile picture URL | yes technically | excluded | Admin-entered fetch URLs are an SSRF surface for no gain; Jellyfin's user image is used (`GET /UserImage?userId=`). |
| Edit library: keep history, archive | yes | baseline | |
| Edit library: custom thumbnail / background URL | yes technically | excluded | Same reason as profile URL. |
| Archive (hidden, still recording), auto-unarchive returning users | yes | baseline | |
| Purge history; Delete (purge + stop recording); Restore | yes | baseline | Audited. |
| Refresh users / libraries list (12 h, on startup, manual) | yes: `GET /Users`, `GET /Library/VirtualFolders` | baseline | |
| Fix match, automatic: re-key history when an item id changes | partial: Jellyfin item id = MD5(type + path) (JF `LibraryManager.cs:797`), so it changes on rename or move | baseline | Catalogue sync re-links by `ProviderIds` plus series/season/episode indices plus path; ambiguous matches are listed for the admin. |
| Fix match, manual: re-key history from old to new item (TT `datafactory.py:2391-2570`) | partial: as above | later | |
| Merge users or libraries | n/a: Tautulli has none | later | Cross-server person linking (ARCHITECTURE.md) covers the common case. |
| Collections table, playlists table | partial (see 3.1) | later | |
| Synced items list and delete | no | excluded | Plex-only. |

### 3.7 Users and access in the interface

Covered in 3.6 (data) and 3.14 (sign-in). Guest access in Tautulli (TT
`plexpy/session.py:141-300`) maps to the Tallyfin `user` role with self scope:
baseline.

### 3.8 Notifications

#### Agents (28, TT `plexpy/notifiers.py:65-93`)

| Tautulli agent | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Tautulli Remote App | n/a | excluded | Tied to Tautulli's push relay. A companion app can use a scoped API token. |
| Boxcar | n/a | later | No demand in sources; reachable through Webhook. |
| Browser | n/a | baseline | In-app notifications over Server-Sent Events. |
| Discord | n/a | baseline | |
| Email (SMTP) | n/a | baseline | |
| Facebook | n/a | excluded | Platform API churn (Tautulli#1063, 76 comments). |
| Gotify | n/a | baseline | |
| GroupMe | n/a | later | |
| Growl | n/a | excluded | Obsolete desktop protocol. |
| IFTTT | n/a | later | Reachable through Webhook. |
| Join | n/a | later | |
| Kodi | n/a | later | |
| LunaSea | n/a | later | |
| Microsoft Teams | n/a | later | |
| MQTT | n/a | later | FB#481 (6). Client library licence to be checked. |
| ntfy | n/a | baseline | |
| Plex Home Theater | n/a | excluded | Plex-only. |
| Plex Android / iOS App | n/a | excluded | Plex-only. |
| Prowl | n/a | later | |
| Pushbullet | n/a | later | |
| Pushover | n/a | baseline | Jellystat#383. |
| Script | n/a | excluded | P4: arbitrary code with the Jellyfin admin credential in reach (TT passes `PLEX_TOKEN` and the API key in the environment, `notifiers.py:3659-3682`). Use Webhook to an external runner. |
| Slack | n/a | baseline | Incoming-webhook format. |
| Telegram | n/a | baseline | Tracearr disc 514 (9). |
| Twitter | n/a | excluded | Platform API churn. |
| Webhook (URL, method, JSON headers, JSON body) | n/a | baseline | Address policy per ARCHITECTURE.md. |
| Zapier | n/a | later | Reachable through Webhook. |
| macOS Notification Center | n/a | excluded | Tallyfin runs as a server. |

Multiple instances per agent, each with its own triggers, text and conditions:
baseline.

#### Triggers (22, TT `notifiers.py:281+`)

| Tautulli trigger | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| `on_play` | yes: new play instance (L3) | baseline | |
| `on_stop` | yes: instance closed (L8) | baseline | |
| `on_pause` | yes: `PlayState.IsPaused` false to true | baseline | |
| `on_resume` | yes: true to false | baseline | |
| `on_error` | no: `PlaybackStopInfo.Failed` is consumed server-side only (JF `SessionManager.cs:1176`) | excluded | Section 8. |
| `on_change` (transcode decision changes) | yes: `PlayMethod`, `TranscodingInfo`, stream indexes (L15) | baseline | |
| `on_intro`, `on_commercial`, `on_credits` | partial: `GET /MediaSegments/{itemId}` (10.10+) types `Intro`, `Commercial`, `Outro`, populated only when a segment provider is installed | later | |
| `on_watched` | yes: L9 crossed during play | baseline | |
| `on_buffer` | no: no buffering field (JF `PlaybackProgressInfo`) | excluded | Section 8. |
| `on_concurrent` | yes: own live state | baseline | |
| `on_newdevice` | yes: first `DeviceId` per user | baseline | |
| `on_created` (media added) | yes: `GET /Items?sortBy=DateCreated` poll; `LibraryChanged` is not delivered to API-key connections (JF `SessionManager.cs:2184-2218`) | baseline | Five-minute poll and the Tautulli 300 s grouping delay. |
| `on_intdown`, `on_intup` | yes: Tallyfin's connection state per server | baseline | |
| `on_extdown`, `on_extup` | no: Plex remote-access reachability | excluded | Plex-only. |
| `on_pmsupdate` (server update available) | partial: compare `Version` with Jellyfin's published releases (an outbound call) | later | Opt-in. |
| `on_plexpyupdate` (Tallyfin update available) | n/a | later | Opt-in release check. |
| `on_plexpydbcorrupt` | n/a | later | PostgreSQL has no equivalent integrity check at backup time; a "database unhealthy" trigger is later. |
| `on_tokenexpired` | yes: Jellyfin answers 401 to the stored credential | baseline | Fires on entering the "credential rejected" state (ARCHITECTURE.md typed outcomes). |

#### Behaviour

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Concurrent gating by streams or distinct IPs, IPv6 /64, threshold 2 (TT `notification_handler.py:153-231`) | yes | baseline | Same defaults. |
| New-device "first time only" | yes | baseline | |
| Stop suppressed past watched percent unless consecutive; resume suppressed at 99 % | yes | baseline | Same defaults. |
| Media-type gating (movie, episode, clip, track) | yes | baseline | Classes per L2. |
| Server-down delay 60 s | yes | baseline | |
| Remote-access-down delay | no | excluded | Plex-only. |
| Update de-duplication by version | n/a | later | With the release check. |
| Custom conditions: parameter, operator, OR-ed values; numeric and string operators; `~` empty; logic string `{1} and ({2} or {3})` (TT `notification_handler.py:234-331`) | n/a | baseline | Parsed by a grammar, never evaluated as code; fuzzed. |
| Conditions skipped on test and manual sends | n/a | baseline | |
| Template parameters: Global, Stream Details, Source Metadata (TT `common.py` `NOTIFICATION_PARAMETERS`) | partial: Plex-specific parameters have no source | baseline | Parameter catalogue served by the API; parameters with no Jellyfin source are omitted, not blank. |
| Template parameters: Plex Remote Access, Plex Update | no | excluded | Plex-only. |
| Template parameters: Tautulli Update | n/a | later | With the release check. |
| Text: `{param}` with format specs, `!u` `!l` `!c`, slicing, media-type tags | n/a | baseline | |
| Text: backtick Python `eval` (`NOTIFY_TEXT_EVAL`) | n/a | excluded | P4. |
| Text preview in the agent editor | n/a | baseline | |
| Posters via Imgur / Cloudinary | n/a | later | Uploads library artwork to a third party. |
| Posters via self-hosted image URL | yes: image proxy | baseline | Attachment where the agent supports upload (Discord, Telegram, email inline); otherwise an expiring signed URL, opt-in. |
| Test send per agent, manual recently-added send, API `notify` | n/a | baseline | |
| Notification log, viewable and clearable | n/a | baseline | Retention-bound. |
| Delivery workers (`NOTIFICATION_THREADS`) | n/a | baseline | Jobs with per-target concurrency and retry (ARCHITECTURE.md). |
| Browser notifications polled by the web app | n/a | baseline | Pushed over Server-Sent Events. |
| Links to TheMovieDB, TVmaze, MusicBrainz, IMDb, TheTVDB in text | yes: `ProviderIds` | baseline | Built from provider ids; no lookup request. |

### 3.9 Newsletters

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Recently Added newsletter with per-library inclusion | yes: `GET /Items?sortBy=DateCreated&sortOrder=Descending&parentId=` per library | baseline | |
| Cron schedule (simple / custom), time frame, active flag | n/a | baseline | |
| Content: movies, shows/seasons/episodes, artists/albums, other video, with posters | yes | baseline | Posters inline (CID) in email; image proxy for the hosted view. |
| Templated subject, body, message; 28 parameters | n/a | baseline | |
| Built-in template, inline-styles option | n/a | baseline | Inline styles always for email. |
| Custom Mako templates folder (`NEWSLETTER_CUSTOM_DIR`) | n/a | excluded | P4: server-side template code. Theme options (colours, logo, sections) are later. |
| Delivery through email config or an existing email agent; HTML or link-only | n/a | baseline | |
| Threaded replies | n/a | later | |
| Save-only to file, custom filename, output directory | n/a | excluded | Issues are stored in PostgreSQL and served by Tallyfin. |
| Self-hosted view `/newsletter/<uuid>` with auth none / password / login | n/a | baseline | "None" relies on an unguessable id; documented as public. |
| Preview, manual send, API send, newsletter log | n/a | baseline | |

### 3.10 Exports and imports

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Metadata exporter (library / playlist / item; csv, json, xml, m3u; metadata, media-info and image levels; custom fields) (TT `plexpy/exporter.py`) | partial: catalogue data available; levels are Plex object-model specific | later | Not requested in any fetched source. |
| Exports table with download and delete | n/a | baseline | For history exports (section 6). |
| Tautulli database import | partial: Plex rating keys do not map; matching by provider ids is possible | later | For Plex-to-Jellyfin migrants. |
| Tautulli `config.ini` import | n/a | excluded | Plex-specific configuration. |
| Download config | n/a | baseline | Settings export without secrets. |
| Download database | n/a | excluded | Whole-database download over HTTP is an exfiltration path (TT reaches it with the API key). Use `pg_dump`. |
| Download Tautulli log | n/a | baseline | Tallyfin log, redacted. |
| Download Plex log | no | excluded | Plex-only. |

### 3.11 API (behaviour)

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Command-style endpoint `/api/v2?cmd=` | n/a | excluded | REST under `/api/v1` described by an OpenAPI document. A read-only Tautulli-compatible subset is later, if a consumer needs it. |
| Key in `X-Api-Key` header or `apikey` query parameter | n/a | excluded | `Authorization: Bearer` only; a credential in a URL is refused. |
| One 32-character full-admin key; mobile tokens also full admin | n/a | excluded | Named, hashed, scoped tokens (ARCHITECTURE.md). |
| `out_type=xml` | n/a | excluded | JSON only. |
| JSONP `callback` | n/a | excluded | |
| CORS preflight with credentials | n/a | baseline | Explicit allowlist, empty by default. |
| Envelope `{response:{result,message,data}}` | n/a | baseline | Replaced by RFC 9457 problem documents for errors and one list envelope. |
| `API_ENABLED` toggle | n/a | baseline | No token exists until one is created; tokens can be disabled globally. |
| Raw SQL (`sql`, `API_SQL`) | n/a | excluded | Jellystat's critical advisories were SQL injection to code execution. |
| `docs`, `docs_md` | n/a | baseline | `GET /api/v1/openapi.json`. |

### 3.12 API commands (123)

Tautulli exports 109 commands from `plexpy/webserve.py` (`@addtoapi`) and 14 from
`plexpy/api2.py`; this list was checked against the source and is complete.
Routes are indicative; the OpenAPI document becomes authoritative once written.

**Activity and history (8)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_activity` | `GET /api/v1/activity` (open play instances, all servers) | baseline |
| `terminate_session` | `POST /api/v1/activity/{id}/stop` with optional message (client-cooperative) | baseline |
| `get_history` | `GET /api/v1/plays` with the filters of 3.3 | baseline |
| `get_stream_data` | `GET /api/v1/plays/{id}` (streams and stream changes) | baseline |
| `delete_history` | `DELETE /api/v1/plays` (ids) | baseline |
| `regroup_history` | `POST /api/v1/maintenance/regroup` (job) | baseline |
| `delete_temp_sessions` | `POST /api/v1/maintenance/close-open-plays` (per server) | baseline |
| `delete_recently_added` | `POST /api/v1/maintenance/flush-recently-added` | baseline |

**Statistics and graphs (13)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_home_stats` | `GET /api/v1/stats/home` | baseline |
| `get_plays_by_date` | `GET /api/v1/stats/series?dimension=media_type&bucket=day` | baseline |
| `get_plays_by_dayofweek` | `…?bucket=weekday` | baseline |
| `get_plays_by_hourofday` | `…?bucket=hour` | baseline |
| `get_plays_per_month` | `…?bucket=month` | baseline |
| `get_plays_by_top_10_platforms` | `GET /api/v1/stats/top?dimension=client` | baseline |
| `get_plays_by_top_10_users` | `…?dimension=user` | baseline |
| `get_plays_by_stream_type` | `…/series?dimension=decision&bucket=day` | baseline |
| `get_concurrent_streams_by_stream_type` | `GET /api/v1/stats/concurrency?bucket=day` | baseline |
| `get_plays_by_source_resolution` | `…/top?dimension=source_resolution` | baseline |
| `get_plays_by_stream_resolution` | `…/top?dimension=delivered_resolution` | baseline |
| `get_stream_type_by_top_10_users` | `…/top?dimension=user&split=decision` | baseline |
| `get_stream_type_by_top_10_platforms` | `…/top?dimension=client&split=decision` | baseline |

**Libraries (15)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_libraries` | `GET /api/v1/libraries` | baseline |
| `get_libraries_table` | same, with table fields | baseline |
| `get_library_names` | same, `fields=id,name` | baseline |
| `get_library` | `GET /api/v1/libraries/{id}` | baseline |
| `get_library_watch_time_stats` | `GET /api/v1/libraries/{id}/stats` | baseline |
| `get_library_user_stats` | `GET /api/v1/libraries/{id}/stats/users` | baseline |
| `get_library_media_info` | `GET /api/v1/libraries/{id}/items` | baseline |
| `get_collections_table` | collections view | later |
| `get_playlists_table` | playlists view | later |
| `edit_library` | `PATCH /api/v1/libraries/{id}` (keep history, archive; no custom image URLs) | baseline |
| `delete_library` | `POST /api/v1/libraries/{id}/delete` (purge and stop recording) | baseline |
| `undelete_library` | `POST /api/v1/libraries/{id}/restore` | baseline |
| `delete_all_library_history` | `POST /api/v1/libraries/{id}/purge` | baseline |
| `delete_media_info_cache` | `POST /api/v1/libraries/{id}/resync` | baseline |
| `refresh_libraries_list` | `POST /api/v1/servers/{id}/sync?kind=libraries` | baseline |

**Users (14)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_users` | `GET /api/v1/users` | baseline |
| `get_users_table` | same, with table fields | baseline |
| `get_user_names` | same, `fields=id,name` | baseline |
| `get_user` | `GET /api/v1/users/{id}` | baseline |
| `get_user_watch_time_stats` | `GET /api/v1/users/{id}/stats` | baseline |
| `get_user_player_stats` | `GET /api/v1/users/{id}/stats/players` | baseline |
| `get_user_ips` | `GET /api/v1/users/{id}/addresses` | baseline |
| `get_user_logins` | `GET /api/v1/audit?subject=…&type=signin` | baseline |
| `logout_user_session` | `DELETE /api/v1/accounts/{id}/sessions` | baseline |
| `edit_user` | `PATCH /api/v1/users/{id}` (friendly name, keep history, guest access, archive; no avatar URL) | baseline |
| `delete_user` | `POST /api/v1/users/{id}/delete` | baseline |
| `undelete_user` | `POST /api/v1/users/{id}/restore` | baseline |
| `delete_all_user_history` | `POST /api/v1/users/{id}/purge` | baseline |
| `refresh_users_list` | `POST /api/v1/servers/{id}/sync?kind=users` | baseline |

**Media (12)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_metadata` | `GET /api/v1/items/{id}` | baseline |
| `get_children_metadata` | `GET /api/v1/items/{id}/children` | baseline |
| `get_item_watch_time_stats` | `GET /api/v1/items/{id}/stats` | baseline |
| `get_item_user_stats` | `GET /api/v1/items/{id}/stats/users` | baseline |
| `get_recently_added` | `GET /api/v1/recently-added` | baseline |
| `search` | `GET /api/v1/search` (local catalogue) | baseline |
| `get_new_rating_keys` | manual item re-link | later |
| `get_old_rating_keys` | manual item re-link | later |
| `update_metadata_details` | manual item re-link (automatic re-link is baseline) | later |
| `pms_image_proxy` | `GET /api/v1/images/{server}/{item}/{type}?tag=` (cached, no arbitrary URLs) | baseline |
| `delete_lookup_info` | excluded: no third-party lookups; links come from `ProviderIds` | excluded |
| `delete_hosted_images` | follows third-party image hosts (later) | later |

**Notifications and newsletters (18)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_notifiers` | `GET /api/v1/notifications/agents` | baseline |
| `get_notifier_config` | `GET /api/v1/notifications/agents/{id}` (secrets write-only) | baseline |
| `add_notifier_config` | `POST /api/v1/notifications/agents` | baseline |
| `set_notifier_config` | `PATCH /api/v1/notifications/agents/{id}` | baseline |
| `delete_notifier` | `DELETE /api/v1/notifications/agents/{id}` | baseline |
| `get_notifier_parameters` | `GET /api/v1/notifications/parameters` | baseline |
| `notify` | `POST /api/v1/notifications/agents/{id}/send` | baseline |
| `notify_recently_added` | `POST /api/v1/items/{id}/notify` | baseline |
| `get_notification_log` | `GET /api/v1/notifications/deliveries` | baseline |
| `delete_notification_log` | `DELETE /api/v1/notifications/deliveries` | baseline |
| `get_newsletters` | `GET /api/v1/newsletters` | baseline |
| `get_newsletter_config` | `GET /api/v1/newsletters/{id}` | baseline |
| `add_newsletter_config` | `POST /api/v1/newsletters` | baseline |
| `set_newsletter_config` | `PATCH /api/v1/newsletters/{id}` | baseline |
| `delete_newsletter` | `DELETE /api/v1/newsletters/{id}` | baseline |
| `notify_newsletter` | `POST /api/v1/newsletters/{id}/send` | baseline |
| `get_newsletter_log` | `GET /api/v1/newsletters/issues` | baseline |
| `delete_newsletter_log` | `DELETE /api/v1/newsletters/issues` | baseline |

**Exports and imports (7)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `export_metadata` | metadata exporter (history export is baseline, section 6) | later |
| `get_export_fields` | metadata exporter fields | later |
| `get_exports_table` | `GET /api/v1/exports` | baseline |
| `download_export` | `GET /api/v1/exports/{id}/file` | baseline |
| `delete_export` | `DELETE /api/v1/exports/{id}` | baseline |
| `import_database` | Tautulli database import | later |
| `import_config` | excluded: Plex-specific configuration | excluded |

**Server and system (33)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `get_server_list` | `GET /api/v1/servers` (configured servers; no plex.tv discovery) | baseline |
| `get_servers_info` | `GET /api/v1/servers` | baseline |
| `get_server_identity` | `GET /api/v1/servers/{id}` (`/System/Info/Public`) | baseline |
| `get_server_info` | same, plus `/System/Info` | baseline |
| `get_server_id` | same (`Id`) | baseline |
| `get_server_friendly_name` | same (`ServerName`) | baseline |
| `get_server_pref` | excluded: Plex preferences; Tallyfin reads named Jellyfin settings internally | excluded |
| `get_pms_update` | Jellyfin release check | later |
| `server_status` | `GET /api/v1/servers/{id}/status` (connection state, last error type) | baseline |
| `status` | `GET /healthz`, `GET /readyz` (no detail without authentication) | baseline |
| `get_tautulli_info` | `GET /api/v1/system/info` | baseline |
| `update_check` | Tallyfin release check, opt-in | later |
| `update` | excluded: self-update (P4) | excluded |
| `restart` | excluded: process supervisor | excluded |
| `get_settings` | `GET /api/v1/settings` (allowlist; secrets never returned) | baseline |
| `get_date_formats` | `GET /api/v1/me/preferences` | baseline |
| `get_geoip_lookup` | local-database geolocation | later |
| `get_whois_lookup` | excluded: sends user IPs to third parties | excluded |
| `get_logs` | `GET /api/v1/system/logs` (recent, redacted) | baseline |
| `get_plex_log` | excluded: Plex-only; Jellyfin logs belong to Jellyfin's dashboard | excluded |
| `download_log` | `GET /api/v1/system/logs/download` | baseline |
| `download_plex_log` | excluded: Plex-only | excluded |
| `download_config` | `GET /api/v1/settings/export` (no secrets) | baseline |
| `download_database` | excluded: use `pg_dump` | excluded |
| `backup_config` | `GET /api/v1/settings/export` | baseline |
| `backup_db` | GUI-triggered database backup | later |
| `delete_cache` | `POST /api/v1/maintenance/clear-cache` | baseline |
| `delete_image_cache` | `POST /api/v1/maintenance/clear-cache?kind=images` | baseline |
| `delete_login_log` | excluded: the audit log is append-only and retention-bound | excluded |
| `sql` | excluded: raw SQL | excluded |
| `docs` | `GET /api/v1/openapi.json` | baseline |
| `docs_md` | same | baseline |
| `arnold` | excluded: novelty command | excluded |

**Mobile (3)**

| Command | Tallyfin capability | Decision |
|---|---|---|
| `register_device` | excluded: Tautulli Remote App protocol; a companion app uses a named token | excluded |
| `set_mobile_device_config` | excluded: same | excluded |
| `delete_mobile_device` | excluded: token revocation covers it | excluded |

Totals: 8 + 13 + 15 + 14 + 12 + 18 + 7 + 33 + 3 = 123.

### 3.13 Settings and operations

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Help & Info: version, changelog, configuration table, scheduled tasks table | n/a | baseline | Scheduled jobs with last/next run and outcome. |
| Help & Info: Tautulli News (remote fetch) | n/a | excluded | Unrequested outbound call. |
| General: date format, time format, week starts Monday | n/a | baseline | Per account, instance default. |
| General: ignore interval, watched percents, group history, regroup, flush temporary sessions | n/a | baseline | Section 5. |
| General: video watched completion behaviour (`WATCHED_MARKER`, credits markers) | partial: `/MediaSegments` `Outro` (10.10+) when populated | later | |
| General: update check, interval, auto-update, repeat, GitHub token, git remote/branch/path, repair git | n/a | excluded | P4. An opt-in release check is listed separately as later. |
| General: debug logging | n/a | baseline | |
| General: mask sensitive information in logs | n/a | baseline | Always on; not a switch. |
| General: mask usernames in logs | n/a | baseline | |
| General: unmask IPs for failed logins (fail2ban, Tautulli#2092) | n/a | baseline | Failed sign-in log line carries the client IP; switchable. |
| General: send anonymous system analytics (on by default in TT) | n/a | excluded | No telemetry (Tautulli#2781, 19). |
| Homepage: section toggles, stat-card toggles, library cards | n/a | baseline | |
| Homepage: activity refresh interval | n/a | baseline | Push; the setting becomes a debounce. |
| Web Interface: system tray, launch at startup, launch browser | n/a | excluded | Server daemon. |
| Web Interface: HTTP port, public URL, HTTP root (sub-path) | n/a | baseline | |
| Web Interface: HTTP proxy mode | n/a | baseline | Trusted proxy CIDRs; forwarded headers ignored from anyone else. |
| Web Interface: allow frame option | n/a | baseline | `frame-ancestors` allowlist, default none. |
| Web Interface: HTTPS with certificate and key | n/a | baseline | Optional; TLS 1.2 minimum. |
| Web Interface: create self-signed certificate | n/a | later | |
| Web Interface: admin username/password | n/a | baseline | argon2id. |
| Web Interface: allow Plex admin login | partial: Jellyfin credential sign-in | baseline | Section 3.14. |
| Web Interface: allow Tautulli (form) login | n/a | baseline | Each sign-in method can be disabled and hidden (Tracearr disc 412, 29). |
| Web Interface: guest access | n/a | baseline | |
| Web Interface: enable API, API key | n/a | baseline | Named tokens. |
| Plex Media Server tab: address, port, TLS, URL, verify, test | yes: `GET /System/Info/Public`, then authenticated `GET /System/Info` | baseline | Per server; URL may include a base path (`NetworkConfiguration.BaseUrl`). |
| Plex server identifier, manual connection, Plex Web URL | partial: `Id` read automatically; Jellyfin web URL for deep links | baseline | |
| Plex logs folder | no | excluded | |
| Cache images | yes | baseline | |
| Monitor server updates | partial | later | With the release check. |
| Users / libraries refresh interval, refresh on startup, auto-unarchive | yes | baseline | |
| Plex.tv account token | no | excluded | Replaced by the Jellyfin credential. |
| Notifications tab: buffer threshold, buffer wait | no | excluded | No buffering signal. |
| Notifications tab: stop past watched, concurrent by IP, concurrent threshold, new device first only, continued-session threshold | n/a | baseline | |
| Notifications tab: group recently added by season/show, delay, flush | n/a | baseline | |
| Notifications tab: server-down threshold | n/a | baseline | |
| Notifications tab: remote-access-down threshold | no | excluded | |
| Notifications tab: self-hosted newsletters, newsletter auth and password, inline styles | n/a | baseline | |
| Notifications tab: custom newsletter templates folder, output directory | n/a | excluded | Section 3.9. |
| 3rd Party APIs: Imgur, Cloudinary | n/a | later | |
| 3rd Party APIs: TheMovieDB, TVmaze, MusicBrainz lookups | n/a | excluded | Links built from `ProviderIds`; no lookups. |
| Import & Backups: backup interval/days, backup buttons | n/a | later | PostgreSQL backups by `pg_dump`; the Helm chart ships a backup job. |
| Import & Backups: cache and export directories | n/a | baseline | |
| Import & Backups: log and backup directories | n/a | excluded | Logs go to standard output; backups are PostgreSQL's (row above). |
| Import & Backups: clear cache, clear image cache, clear exports | n/a | baseline | |
| Tautulli Remote App tab | n/a | excluded | |
| Scheduled tasks (TT `plexpy/__init__.py:432-505`) | n/a | baseline | Job table with leases (ARCHITECTURE.md). |
| Database maintenance (optimize, vacuum, integrity check) | n/a | excluded | PostgreSQL autovacuum; readiness probe checks the database. |
| Image proxy with cache and resize parameters | yes: `GET /Items/{id}/Images/{type}?tag=&maxWidth=` | baseline | Blur and opacity done client-side. |
| Logs: file logs, API log, websocket log | n/a | baseline | Structured logs; ingest connection history per server. |
| Plex log reader | no | excluded | |
| JavaScript error logging endpoint (`log_js_errors`) | n/a | excluded | Unauthenticated log injection surface. |
| Anonymous redirect for outbound links | n/a | baseline | `rel="noreferrer noopener"` on every outbound link. |
| Docker mount check | n/a | baseline | Readiness check of writable cache path. |
| Packaging: Docker image | n/a | baseline | Multi-arch, non-root. |
| Packaging: Windows/macOS installers, snap, flatpak | n/a | excluded | The single static binary covers non-Docker installs (decision 7). |
| Packaging: init scripts | n/a | baseline | A systemd unit example. |

### 3.14 Security and authentication

| Tautulli feature | Jellyfin feasibility | Tallyfin | Note |
|---|---|---|---|
| Admin username/password (PBKDF2) | n/a | baseline | argon2id with bounded concurrent hashing. |
| Plex OAuth sign-in for admin and guests | partial: Jellyfin Quick Connect (`/QuickConnect/Initiate`, `…/Connect`, `/Users/AuthenticateWithQuickConnect`) or `POST /Users/AuthenticateByName` | baseline | Decision 4. Quick Connect preferred: no password passes through Tallyfin. |
| HTTP Basic auth mode | n/a | excluded | Credentials on every request; tokens or proxy sign-in instead. |
| JWT cookie, 60 min or 30 days, recorded server-side | n/a | baseline | Opaque random session token, only its HMAC stored; idle and absolute expiry. |
| Guest access limited to own data and shared libraries | partial: per-user library access from `Policy.EnabledFolders` | baseline | `user` role, self scope; filtered in SQL before `LIMIT`. |
| Login rate limit 10 per 300 s per IP | n/a | baseline | Per address and per account; Jellyfin itself has none (JF `UserManager.cs:676-700`). |
| No password set gives open access from private addresses (`ALLOW_PUBLIC_NO_PASSWORD`) | n/a | excluded | Tallyfin serves only the setup page until an owner exists (GHSA-wf26-fcfp-8c3h). |
| CSRF token on POST/PUT/DELETE | n/a | baseline | State is never changed by GET. |
| Security headers, minimum TLS | n/a | baseline | Plus Content Security Policy without `unsafe-inline`. |
| Forced logout of a user's sessions | n/a | baseline | |
| OpenID Connect (not in Tautulli) | n/a | baseline | Tautulli#1990 (22). |
| Trusted reverse-proxy header (not in Tautulli) | n/a | baseline | Streamystats#393 (18). |

## 4. Plex-only features (excluded)

Each has no meaning outside Plex.

| Feature | Reason |
|---|---|
| plex.tv account token, Plex OAuth, token-expiry check | Jellyfin uses local accounts and its own tokens. `on_tokenexpired` is reused for "Jellyfin credential rejected". |
| Server discovery through plex.tv, plex.direct, server URL refresh | Jellyfin servers are configured by URL. |
| plex.tv user list, shared-library invitations, Plex Home, per-user content filters, sync flags, emails | Jellyfin has none; per-user library access comes from `Policy.EnabledFolders`. |
| Geolocation through plex.tv | Replaced by a local database (later). |
| Relay detection, `secure` flag, remote-access reachability and its parameters | No Jellyfin equivalent. |
| Synced items, optimized versions | No Jellyfin equivalent. |
| Plex Pass requirement for terminate | Jellyfin needs none. |
| Plex server update monitoring with channels and distros | Jellyfin release check is later and simpler. |
| Plex log viewer and download | Jellyfin logs stay in Jellyfin's dashboard. |
| Plex websocket model (`playing`, `timeline`, `reachability`), `sessionKey`, `ratingKey`, guid | Replaced by Jellyfin's `Sessions` snapshots and Tallyfin's own play-instance key. |
| Quality profile names, bandwidth reservation, throttled state | Not reported by Jellyfin. |
| Plex markers and the marker-based watched rule | Partly replaceable by `/MediaSegments` (later). |
| Live TV synthetic library and Plex channel fields | Jellyfin Live TV fields are used instead. |
| Video preview thumbnails (BIF) | Jellyfin trickplay is later. |
| Agents Plex Home Theater, Plex Android/iOS App; `plex_url` and `PLEX_*` parameters | Plex-only. |
| Plex Web deep links, XML shortcut | Jellyfin web deep links replace them. |
| Exporter image levels based on Plex "locked/selected" fields | Plex object model. |

## 5. Session lifecycle and accounting rules

These rules are the specification for the ingest state machine and its tests.
Every rule has a test built from a scripted timeline of `Sessions` snapshots.
Times are Tallyfin's receive time (UTC, millisecond precision). Defaults are
configurable per instance unless marked fixed.

### 5.1 Inputs and Jellyfin's own behaviour (facts)

| Fact | Source |
|---|---|
| Playback changes arrive only as a full `Sessions` snapshot; there is no PlaybackStart/Stopped websocket message. | JF `MediaBrowser.Model/Session/SessionMessageType.cs` |
| A subscriber gets a forced (immediate) snapshot on session start/end, playback start/stop, capability change and every real client check-in; other changes are sent at most every `intervalMs`. No initial snapshot on subscribe. | JF `Jellyfin.Api/WebSocketListeners/SessionInfoWebSocketListener.cs`, `BasePeriodicWebSocketListener.cs` |
| `PlayState.PositionTicks` is extrapolated by the server at 1x between client reports and keeps advancing if the client dies. | JF `SessionManager.cs:903` |
| The web client reports progress every 10 s and on pause, unpause and other events. | jellyfin-web `playbackmanager.js:3372` |
| `LastPlaybackCheckIn` changes only on real client check-ins. | JF `SessionManager.cs` (`OnPlaybackProgress`) |
| Jellyfin stops a play whose last check-in is older than 5 min, checked every 5 min (so 5 to 10 min). | JF `SessionManager.cs:639` (`CheckForIdlePlayback`) |
| Played thresholds: below `MinResumePct` (5) not played; above `MaxResumePct` (90) or within 1 s of the end played; otherwise played if runtime under `MinResumeDurationSeconds` (300). Audiobooks: `MinAudiobookResume` / `MaxAudiobookResume` (5 min each). Unknown runtime: assumed played. Readable at `GET /System/Configuration`. | JF `Emby.Server.Implementations/Library/UserDataManager.cs:455`, `ServerConfiguration.cs:133-164` |
| `UserData.PlayCount` counts starts, not completions. | JF `SessionManager.cs:844` |
| An API-key websocket must send `KeepAlive`; the server drops it after 60 s of silence. | JF `SessionWebSocketListener.cs` |
| `ServerRestarting` and `ServerShuttingDown` are broadcast to every websocket session, including API-key connections. | JF `MediaBrowser.Model/Session/SessionMessageType.cs`, `SessionManager.cs` |

### 5.2 Defaults

| Setting | Default | Range | Tautulli equivalent |
|---|---|---|---|
| `sessions_interval` (websocket `SessionsStart` interval) | 5 s | 1–10 s | none (Plex pushes) |
| `reconcile_interval` (`GET /Sessions?activeWithinSeconds=960`) | 60 s | 30–600 s (floor fixed) | full reconcile only at websocket start (TT `web_socket.py:47`) |
| `keepalive_interval` | 30 s | fixed | websocket ping 10 s |
| `checkin_grace` | 60 s | 30–300 s | none |
| `stale_close_after` | 5 min | 2–30 min | 5 min after last websocket event (TT `activity_handler.py:152-155`) |
| `server_down_close_after` | 15 min | 5–120 min | sessions stopped immediately on disconnect (TT `web_socket.py:76-91`) |
| `min_play_video` (movie, episode, music video, other video, live TV, audiobook) | 120 s | 0–600 s | `LOGGING_IGNORE_INTERVAL` 120 s (movie, episode only) |
| `min_play_track` | 15 s, for tracks with runtime ≥ 30 s | 0–60 s | 15 s (see note in L10) |
| `watched_mode` | `server` | `server`, `fixed` | fixed percent |
| `watched_percent` movie / episode / track / other (track in both modes, the rest in `fixed` mode) | 85 / 85 / 50 / 85 | 50–100 | `MOVIE_`/`TV_`/`MUSIC_WATCHED_PERCENT` 85 |
| `end_snap` (fixed mode) | 10 s | 0–60 s | stop within 10 s of end snaps to end (TT `activity_handler.py:159-175`) |
| `group_history` | on | on/off | `GROUP_HISTORY_TABLES` on |
| `resume_tolerance` | 60 s | 0–300 s | none (requires `view_offset` not to go backwards) |
| `rejoin_window` | 30 s | 0–120 s | none |
| `continued_session_threshold` | 15 s | 0–300 s | `NOTIFY_CONTINUED_SESSION_THRESHOLD` 15 s |
| `live_group_window` | 24 h | fixed | 24 h (TT `activity_processor.py:485-571`) |

### 5.3 Rules

**L1 Observation.** Each `Sessions` message and each reconcile `GET /Sessions`
result is a full snapshot for one server. Snapshots for one server are applied in
receive order by a single writer. A snapshot is "continuous" with the previous
one when the websocket stayed connected with keep-alives acknowledged in
between, or when reconcile polls succeeded at most `2 × reconcile_interval`
apart. The first snapshot after a Tallyfin start is never continuous.
Tautulli: Plex events plus a reconcile at websocket start. Jellyfin:
snapshot push. Test: two snapshots across a websocket drop are not continuous.

**L2 Recordable sessions.** A session is ignored when any of these holds:

- its `DeviceId` is Tallyfin's own device id (Tallyfin's connection appears in
  `/Sessions` as a userless session, JF `AuthorizationContext`);
- it has no `NowPlayingItem`;
- `NowPlayingItem.Type` is not recordable, or the item is an extra (`ExtraType`
  set: observed as `Trailer` on a local trailer, and `BehindTheScenes` on an
  item of type `Video`);
- the Jellyfin user or the library is excluded (privacy: excluded means not
  stored anywhere, including raw payloads). The library of an item is the
  `CollectionFolder` in `GET /Items/{id}/Ancestors?userId=`; without `userId`
  the answer holds folders on disk only, and a local extra has no ancestors
  (observed).

| `BaseItemKind` | Class | Tautulli logs it |
|---|---|---|
| `Movie` | movie | yes |
| `Episode` | episode | yes |
| `Audio` | track | yes |
| `MusicVideo` | music_video | no (clip) |
| `Video` | other_video | no |
| `AudioBook` | audiobook | no |
| `TvChannel`, `LiveTvProgram` | live_tv | Live TV yes |
| `Recording` | other_video | n/a |
| `Trailer`, `Photo`, `Book`, folders | not recorded | no |

**L3 Play-instance identity.** Tallyfin keys an open play instance by (server,
`Session.Id`, `UserId`, `NowPlayingItem.Id`) and gives it its own UUID. A
snapshot showing a recordable session with no matching open instance opens one
(`started_at` = snapshot time, `start_position` = `PositionTicks`), unless L13
applies. Tautulli keys on Plex `sessionKey`. Jellyfin `Session.Id` is per
client+device (+user from 12.0) and `PlaySessionId` is not exposed (JF
`SessionInfoDto.cs`). Test: two consecutive episodes in one Jellyfin session
produce two instances.

**L4 Item or user change.** When an open instance's session shows a different
`NowPlayingItem.Id` or `UserId`, the instance closes (`end_reason=item_change`,
`stopped_at` = snapshot time) and a new one opens at the same time. A change of
`MediaSourceId` (alternate version) or of audio/subtitle index is not an item
change; it is a stream change (L15). A change to an item that is not recorded
closes the instance and opens none. When the snapshot is not continuous (L1),
the L8 row for a reconnect applies instead: the change did not necessarily
happen at the snapshot time. Tautulli: rating key / guid mismatch forces
stop then start (TT `activity_handler.py:344-347`).

**L5 Restart of the same item.** When the same item continues in the same session
but the position falls below `MinResumePct` of runtime (fixed mode: 5 %) after
the instance had reached the watched threshold (L9), the instance closes
(`end_reason=restart`) and a new one opens. Test: watch to 95 %, seek to 0:10,
expect two instances, the first watched.

**L6 Time crediting.** For consecutive continuous snapshots at `t_i` and
`t_(i+1)`, the interval is credited by the state observed at `t_i`: `playing` to
`play_ms`, `paused` to `paused_ms`. Playing credit stops at
`last_checkin + checkin_grace`, where `last_checkin` is the most recent
`LastPlaybackCheckIn` observed; the remainder goes to `unobserved_ms`. An
interval between non-continuous snapshots is credited entirely to
`unobserved_ms`. All arithmetic is in integer milliseconds; nothing is rounded
per interval (the legacy implementation rounded each gap to whole seconds and
drifted): snapshot times are read to the millisecond. The check-in that limits
an interval is the one known when it began. Time already credited past the point
where a play turns out to have ended (L8) is taken back, paused time included. Tautulli: `play duration = stopped − started − paused_counter` (TT
`activity_processor.py:227`). Invariant tested: `play_ms + paused_ms +
unobserved_ms = stopped_at − started_at`.

**L7 Pause accounting.** `pause_count` increments on every playing-to-paused
transition. Paused time is credited by L6, not by sampling every 60 s as Tautulli
does (TT `activity_handler.py:197-207`). Pause and unpause are client check-ins
and arrive as forced snapshots, so a pause shorter than `sessions_interval` is
still seen when the client reports it. A play that is paused when first seen has
no such transition. Test: a 3 s pause inside a 5 s interval is
counted once with 3 s ± receive latency.

**L8 End of a play.** An open instance closes when the first of these happens:

| Condition | `stopped_at` | `end_reason` |
|---|---|---|
| A continuous snapshot shows the session without `NowPlayingItem`, or omits the session | snapshot time, or `last_checkin + checkin_grace` if earlier | `stopped` |
| L4 or L5 | snapshot time | `item_change`, `restart` |
| `ServerRestarting` or `ServerShuttingDown` received | message time | `server_restart` |
| No new `LastPlaybackCheckIn` for `stale_close_after` while playing | `last_checkin + checkin_grace` | `stale` |
| Server unreachable for `server_down_close_after` | last continuous snapshot time | `server_down` |
| After a reconnect or a Tallyfin restart, the first snapshot no longer shows the session | last continuous snapshot time | `server_down` or `tallyfin_restart` |
| An admin closes open plays (`delete_temp_sessions`) | action time | `admin` |

`last_checkin` is the time Tallyfin first saw the session's current
`LastPlaybackCheckIn`, so that one clock times a play. A play closed as `stale`
or by an admin while its session still shows the item is not opened again until
the session checks in.

A failed poll or a dropped websocket never closes a play by itself (bindery
requirement 24). Open instances are stored durably, so a Tallyfin restart
resumes them. `final_position` is the `PositionTicks` of the latest snapshot in
which `LastPlaybackCheckIn` advanced, not the extrapolated value. Tautulli closes
every session immediately on disconnect and force-stops after 5 minutes without
events. Tests: one per row.

**L9 Watched.** Evaluated with `final_position` at close, and live on each check-in
for `on_watched` (fires at most once per instance, as TT
`activity_handler.py:459-471`).

- `server` mode (default, P1): Jellyfin's own rule with that server's values —
  percent `< MinResumePct`: not watched; percent `> MaxResumePct` or
  `runtime − position ≤ 1 s`: watched; otherwise watched if runtime
  `< MinResumeDurationSeconds`. Audiobooks use `MinAudiobookResume` /
  `MaxAudiobookResume`. Values are read from `GET /System/Configuration` on
  connect and on each catalogue sync, and stored with each play.
  Tracks are the exception: watched if `position ≥ watched_percent(track) ×
  runtime`, because Jellyfin has no stop rule for them (below).
- `fixed` mode: watched if `position ≥ watched_percent(class) × runtime` or
  `runtime − position ≤ end_snap`. This reproduces Tautulli's default
  (`WATCHED_MARKER` 0 behaviour, TT `helpers.py:1734-1760`).
- Unknown or zero runtime: not watched, percent null. Jellyfin assumes played;
  Tallyfin does not.
- Live TV: not applicable; shown as "live".

Rationale for `server` default: Tallyfin's "watched" then agrees with Jellyfin's
own played mark for the same play. Compared on 10.11.11, 12.0 and 12.4 for video
and audiobooks at both sides of every limit.
Tracks differ (decided 2026-12-04): Jellyfin marks a track played the moment it
starts, and its resume thresholds would mark a song under
`MinResumeDurationSeconds` watched after `MinResumePct` of it. Tallyfin uses
half the runtime by default; Tautulli's default is 85 %.

**L10 Counted plays.** An instance counts as a play when `play_ms ≥
min_play(class)`. Tracks use `min_play_track` only when runtime ≥ 30 s; shorter
tracks always count; a track of unknown runtime needs the minimum. Instances below the minimum are kept with
`counted=false`, excluded from history, statistics and notifications by default,
and visible with a filter (P3; Tautulli drops them, TT
`activity_processor.py:219-249`). Note: Tautulli's track rule compares a
millisecond duration with `30` (`helpers.cast_to_int(session['duration']) >=
30`, TT `activity_processor.py:238`), so it applies to every track; Tallyfin
implements the evident intent, 30 seconds. `on_play` is sent at open; `on_stop`
only for counted plays.

**L11 Duration.** History duration is `play_ms`. Paused column is `paused_ms`.
`unobserved_ms` is shown in the play detail and never added to either.

**L12 Grouping of resumed plays** (when `group_history` is on). A counted
instance joins the group of the same user's previous counted instance of the same
item on the same server when all hold: the previous instance was not watched (L9); the
new `start_position ≥ previous final_position − resume_tolerance`. Otherwise it
starts its own group. Live TV: same channel and same `CurrentProgram` started
within 24 h. Tautulli rule: TT `activity_processor.py:485-571`, which requires
the new offset to be at least the previous one with no tolerance; Tallyfin adds
the tolerance because clients rewind on resume. Regroup recomputes all groups
with the current settings. Test: stop at 40 %, resume at 39.5 %, one group.

**L13 Rejoin.** When an instance closed with `end_reason=stopped` and, within
`rejoin_window`, a play opens for the same server, user, `DeviceId` and item at a
position within `resume_tolerance` of `final_position`, the closed instance is
reopened instead of a new one being created. The gap goes to `unobserved_ms` and
a stream-change event records the restart. Purpose: clients that restart
playback to switch audio or subtitle tracks, and short disappearances, must not
create extra plays (Jellystat#320, Jellystat disc 380). The web client is not
such a client: changing the audio or subtitle track keeps the session and the
item and sends no stop (observed on 10.11 and 12.4). *(Inference: other clients
are unverified.)*

**L14 Initial versus continued session.** A new instance is `initial` when
`started_at − last stopped_at` for the same user, `DeviceId` and class is at
least `continued_session_threshold`. Used by notification parameters, as TT
`activity_processor.py:717-730`.

**L15 Stream changes.** On every snapshot Tallyfin projects, per open instance,
the play method and each selected stream (video, audio, subtitle) with source
and delivered properties. When the projection changes, the current stream
segment is closed (`valid_to`), a new one opens, and a stream-change event is
stored. `on_change` fires when the play method or any stream decision changes
(Tautulli: transcode decision change, TT `activity_handler.py:381-382`).
The projection is: play method, media source, delivered container, transcode
reasons, server HW setting and, for each stream, its index, decision, delivered
codec and resolution. Bitrate, transcode speed and progress change with every
report and open no segment. A transcode that reports no `TranscodingInfo` in one
snapshot keeps the segment it had. A decision that only becomes known, or stops
being reported, does not fire `on_change`. A rejoin (L13) always opens a
segment, with cause `rejoin`.

**L16 Concurrency.** Concurrent streams at time `t` = counted instances with
`started_at ≤ t < stopped_at`; open instances count. "Most concurrent" is the
maximum over the range, overall and per decision class (TT
`datafactory.py:1300-1370`).

**L17 User attribution.** A play belongs to `UserId`. Users in
`AdditionalUsers` are stored as participants and are not credited in statistics
by default. Everyone seen in the session during the play is a participant. Users
are matched by Id, never by name (12.0 made usernames
case-insensitive).

**L18 Time zones.** Timestamps are stored in UTC. Day, hour, weekday and month
buckets use the account's IANA time zone (instance default otherwise) with the
configured week start; daylight-saving transitions are tested.

**L19 Server identity across upgrades.** Plays are keyed by the server's
`SystemId`, which survives upgrades. The 12.0 change of `Session.Id`
derivation has no effect because L8 closes plays on `ServerRestarting`, and L3
includes `UserId`.

## 6. Additions beyond Tautulli

Ranked by user demand (ranking and counts from the user-sentiment research;
counts across repositories are not comparable in absolute terms).

| Rank | Addition | Evidence | Tallyfin |
|---|---|---|---|
| 1 | Accurate plays and watch time, with published rules | Jellystat#320 (4), disc 380 (3), #536, #75 (3); Playback Reporting plugin #16 (5), #97, #119, #81, #113, #69; FB#633 "Watched History" (837) | baseline: section 5 |
| 2 | Stream control: kill a stream | FB#301 (402) | baseline (decision 5) |
| 2 | Per-user concurrent stream limit with automatic action | FB#1444 (86) | later: rule on `on_concurrent` that messages or stops the newest play (client-cooperative) |
| 3 | OpenID Connect and reverse-proxy sign-in | Tracearr#31 (28), disc 434 (15); Streamystats#393 (18), #132 (6); Tautulli#1990 (22); Jellystat#350 (3) | baseline (decision 4) |
| 4 | Multi-server | Tautulli#113 (95), #1871 (11); Jellystat#53 (4) | baseline (decision 4) |
| 5 | Non-admin, guest and anonymised views | Jellystat#261 (12), disc 262 (8); Streamystats#401 (3), #36 (2); Tracearr disc 417 (8), disc 800 (7) | baseline (decision 4); anonymised public summary page baseline |
| 6 | Low load on Jellyfin and on the host | Jellystat#328 (10), #298 (9), #369 (9); Streamystats#528 (6), #388 (5), #379 (3) | baseline: decision 3, footprint target |
| 7 | Per-stream detail: audio/subtitle transcode distinction, transcode reasons, hardware setting | Jellystat#211 (6), #132 (5), #30 (3); Tracearr disc 409 (10), disc 1176 (5), #331 (3); Tautulli#496 (18) | baseline: per-stream records, `TranscodeReasons` stored |
| 8 | Admin statistics digest newsletter | Tautulli#1428 (17), Tracearr disc 1359 (3) | later |
| 8 | Newsletter unsubscribe | Tautulli#1910 (3) | later: `List-Unsubscribe` mailto header first |
| 9 | Per-user subscriptions to new episodes of a show | FB#74 (50) | later |
| 9 | Buffering notification | Tracearr disc 554 (8) | excluded: no buffering signal (section 8) |
| 10 | Prometheus metrics | Playback Reporting plugin #72 (29); FB#470 (56), FB#3299 (22) | baseline: `/metrics` (authenticated) with playback gauges and per-upstream metrics |
| 10 | Public API | Tracearr#68 (9) | baseline: OpenAPI-described REST with scoped tokens |
| 11 | History import | Tracearr#29 (9), #41 (3); Jellystat#13 (4), #249 (5), #533 (5), #319 (4); Streamystats#20 | baseline: Playback Reporting plugin, Jellystat backup, Jellyfin activity log (30 days); `UserData` snapshot as "played before Tallyfin" markers, not plays |
| 12 | Library analytics: never watched, stale media | Jellystat#172 (6), #409 (3), #141 (3); Tautulli#1426 (10), #1403 (4); Tracearr#125 (2); FB#65 (36) | baseline: never-watched and last-played views from the catalogue |
| 12 | Library size and growth history | Jellystat#245 (2) | later |
| 13 | Per-item watch history | Tracearr disc 591 (18) | baseline (parity: info page) |
| 14 | Server resource graphs (CPU, RAM, network) | FB#1376 (42), FB#3796 (19) | excluded: Jellyfin does not expose host metrics to API clients; Jellyfin's optional Prometheus endpoint (`EnableMetrics`) is the right source |
| 15 | PostgreSQL rather than SQLite | Tautulli#1556 (91); opposite asks Jellystat#85 (6), Streamystats#366 (3) | baseline (decided); all-in-one image answers "fewer containers" |
| 16 | Exclusions and privacy switches | FB#1161 (33), FB#1536 (4); Streamystats#204 (2); Tracearr disc 589 (8), #17 (2) | baseline: THREAT_MODEL.md privacy controls |
| 17 | History export (CSV, JSON) | Tautulli#1778 (declined) | baseline |
| 17 | Live TV statistics | Jellystat#244 (7), #177 (6) | baseline for recording (L2); dedicated views later |
| 17 | Account-sharing detection | Tautulli#617 (14) | later (decision 6) |
| 17 | Year-in-review recaps | rewindarr (383 stars), jellyfin-wrapped (88 stars) | later |
| 17 | Bandwidth | Tautulli#665 (15), Tracearr disc 438 (9), disc 722 (9) | partial: estimates labelled as such (section 8) |
| 17 | Translations | Tracearr#290 (2); Tautulli declined as a retrofit (Tautulli#2341) | baseline: externalised strings from the first page; English only at first |
| 17 | First day of week, date formats | Tracearr disc 661 (8), disc 786 (5) | baseline (parity) |
| — | Stream count in the browser tab title | Jellystat disc 487 | baseline |
| — | Hide unused sign-in methods | Tracearr disc 412 (29) | baseline |
| — | Container hygiene: configurable UID/GID, `_FILE` secrets, health check reflecting database state, sub-path | Jellystat#148 (6), #445 (3), #18; Streamystats README | baseline |
| — | Backup and restore from the interface | Tracearr#170 (4), disc 427 (6) | later |

## 7. Excluded and deferred items

### 7.1 Requests Tautulli declined

| Request | Tautulli's stated reason | Tallyfin |
|---|---|---|
| Jellyfin support (#1597, #1999) | complete rewrite needed | the purpose of Tallyfin |
| Emby support (#2568 and others) | outside scope | excluded (decision 1) |
| Multi-server (#1871, #113) | complete rewrite needed | baseline |
| PostgreSQL (#1556) | needs a rewrite to SQLAlchemy | baseline (decided) |
| Email OAuth 2.0 (#2407) | cannot embed client secrets; will not hold users' Google/Microsoft tokens | excluded, same reason; SMTP with app passwords |
| Newsletter unsubscribe (#1910, #1774) | needs public exposure | later (`List-Unsubscribe` mailto first) |
| ntfy (#2000, #2160) | use the Webhook agent | baseline |
| WhatsApp (#2035) | not planned | excluded: no supported self-hosted API |
| Recently-removed notification (#1906) | would need a copy of the whole library | later: Tallyfin keeps a catalogue, so removals are detectable |
| Overload/buffering alert (#1881) | buffering trigger unreliable | excluded: no buffering signal |
| Translations (#2341, #1807, #2260) | too much work to retrofit | baseline framework |
| Trakt (#1842) | does not interact with Trakt | excluded: sends viewing history to a third party; out of scope |
| Watch-history export/import (#1778) | database backup covers it | baseline export (section 6) |
| Import pre-install history (#2181, #1611) | wont-fix | baseline importers (section 6) |
| Disk space display (#2587) | out of scope | later: `GET /System/Info/Storage` (10.11+, elevation) |
| Library-only public view (#2170) | out of scope | baseline: anonymised public summary page, off by default |
| Multiple Discord webhooks per agent, run any file as agent, ListenBrainz (#2366, #2249, #2241) | wont-fix | multiple agent instances: baseline; run any file: excluded (P4); ListenBrainz: later |

### 7.2 Other exclusions

| Item | Reason |
|---|---|
| Emby, Plex | Decision 1. |
| Jellyfin plugin form | Decided: separate service. |
| Tracearr-style real-time plugin inside Jellyfin | Tallyfin uses only Jellyfin's network API. |
| Webhook-plugin ingestion as a primary source | Plugin delivery has no retry for playback events (jellyfin-plugin-webhook `ItemAddedManager.cs` only); it is later as an optional enrichment (`PlayedToCompletion`). |
| Raw SQL endpoint, custom-query endpoint | Section 3.11. |
| Code execution features (Script agent, text `eval`, Mako templates, self-update, git checkout, server-side file browsing) | P4. |
| Third-party lookups by default (whois, plex.tv geolocation, metadata lookups, telemetry, remote news) | Privacy; every outbound call is an operator choice. |
| Server resource graphs | Section 6, rank 14. |

## 8. What Jellyfin cannot supply, and how the UI says so

Rule: the UI never shows a value Tallyfin does not have. A missing datum is
shown as "not reported by Jellyfin" (tooltip with the reason), never as zero, an
empty string or a guess. A derived value carries a "derived" or "estimated"
marker whose tooltip states the derivation. Columns that can never be filled are
omitted, not shown empty.

| Datum | Jellyfin status | Tallyfin presentation |
|---|---|---|
| Buffering events and count | not available: no field in `PlaybackProgressInfo`; the web client's event name is dropped | No buffer column, no `on_buffer` trigger. |
| Playback errors | not available: `PlaybackStopInfo.Failed` is server-internal | No error trigger; a play that ends early is just a play. |
| Measured per-stream bandwidth | not available | "Bitrate (estimated)" from `TranscodingInfo.Bitrate` when transcoding, else source bitrate; header total marked "estimated". |
| Relay, secure connection | not available | Not shown. |
| Transcode throttling | not available | Not shown; transcode speed shown as "derived" (encode fps / source fps). |
| Hardware transcode actually used | not available: `HardwareAccelerationType` is the server setting | "Server HW setting: qsv"; non-admin `/Sessions` reads it as `none` (JF `SessionManager.cs:2165-2176`), so Tallyfin only trusts values it reads with its own credential. |
| Delivered dynamic range, delivered Atmos | not available | Shown only when the stream is direct; otherwise "not reported". |
| Subtitle delivery method | partly derivable | "Burn-in (derived)" when inferred from `TranscodeReasons`; otherwise "not reported". |
| LAN / WAN | derivable; wrong behind a proxy missing from Jellyfin's `KnownProxies` | "LAN", "WAN" or "unknown"; warning banner when many users share one private address. |
| Cellular network | not available | Not shown. |
| Exact pause instants | sampled through check-ins | Paused time shown normally; play detail shows observation gaps (`unobserved_ms`). |
| Position between check-ins | extrapolated by the server | Progress bar shows the extrapolated value while live; history uses the last checked-in position (L8). |
| Per-play key | not available (`PlaySessionId` hidden) | Tallyfin's own id. |
| User email, full name | not available | Not shown; admin-entered email for newsletters is separate and marked as such. |
| History before Tallyfin | partial: Playback Reporting plugin (default 3 months, 20 s granularity), activity log (30 days, start/stop only), `UserData` (last played, start count) | Imported plays are marked with their source and coarser precision; `UserData` markers are not plays. |
| Downloads and sync | partial: `UserDownloadingContent` activity entries only | Later "downloads log"; no sync page. |
| Server host CPU/RAM | not available | Not shown. |
