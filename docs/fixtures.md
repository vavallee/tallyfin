# Recorded fixtures

Fixtures under `internal/jellyfin/testdata` are what real Jellyfin servers
answered, redacted as they were recorded and checked by the scanner on every test
run. Do not edit them by hand. Server behaviour is recorded as
`internal/jellyfin/testdata/README.md` says; this file covers behaviour that
needs a client.

## The web client

`TestIntegration_WebClient` drives the server's own web client in a headless
browser and records, five times a second, what `GET /Sessions` shows whenever it
changes, and what the client reported:

| Fixture | Scenario | Register |
|---|---|---|
| `v2/tracks` | play, pause, change audio and subtitle tracks, stop | V2 |
| `v9/syncplay` | two users in a SyncPlay group | V9 |
| `v7/livetv` | a channel from an M3U tuner with an XMLTV guide | V7 |

The media is made by `test/integration/jellyfin/client-media.sh`; the users are
the harness's synthetic ones. The browser is the Playwright image pinned in
`test/integration/jellyfin/web_test.go`, running `web/record.mjs` with the
`playwright-core` version of `web/package.json`. The two versions move together,
by hand.

The integration workflow runs it on every line. To run or record it:

    scripts/ci/jellyfin-up.sh <line>
    TALLYFIN_IT_URL=http://127.0.0.1:58096 TALLYFIN_IT_WEB=1 \
    TALLYFIN_IT_RECORD="$PWD/internal/jellyfin/testdata/jellyfin" \
      go test -tags integration -timeout 15m ./test/integration/jellyfin -run WebClient

Delete a behaviour's directory first, keep only the versions the register in
`internal/jellyfin/verification_test.go` names, read the files, and run
`go test ./internal/jellyfin`, which scans and replays them.

The web client's pages are not an interface: a new Jellyfin version can move a
button and fail the script without any change in what Tallyfin reads.

## Other clients

None is recorded. How they behave on a track change, and whether they join
SyncPlay the same way, is unverified; there is no recorder for a client driven by
hand.
