# Recordings of real Jellyfin servers

One directory per server version, written by `TestIntegration_Record` in
`test/integration/jellyfin` against the disposable servers of that package, and
redacted as they were recorded. Do not edit by hand. To record again:

    scripts/ci/jellyfin-up.sh <line>
    TALLYFIN_IT_URL=http://127.0.0.1:58096 TALLYFIN_IT_RECORD=<dir> \
      go test -tags integration -run Record ./test/integration/jellyfin

Read a new recording before committing it.

The `v<n>` directories are the behaviours of `docs/ROADMAP.md` section 3.3,
written by the `TestIntegration_V<n>_…` tests:

    TALLYFIN_IT_RECORD=<absolute dir> go test -tags integration -run 'TestIntegration_V[0-9]+_' …
    TALLYFIN_IT_RECORD=<absolute dir> scripts/ci/jellyfin-upgrade.sh <12.x line>   # v12

The `v2`, `v7` and `v9` directories need the web client: `docs/fixtures.md`.

Delete a behaviour's directory before recording it again: answers are numbered,
and a stale one would be left behind.
