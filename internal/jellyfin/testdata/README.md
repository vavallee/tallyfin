# Recordings of real Jellyfin servers

One directory per server version, written by `TestIntegration_Record` in
`test/integration/jellyfin` against the disposable servers of that package, and
redacted as they were recorded. Do not edit by hand. To record again:

    scripts/ci/jellyfin-up.sh <line>
    TALLYFIN_IT_URL=http://127.0.0.1:58096 TALLYFIN_IT_RECORD=<dir> \
      go test -tags integration -run Record ./test/integration/jellyfin

Read a new recording before committing it.
