// Package jellyfinit holds the tests that run internal/jellyfin against real
// Jellyfin servers (docs/ROADMAP.md section 3.2). They are behind the
// integration build tag and need a disposable server:
//
//	scripts/ci/jellyfin-up.sh 12-current
//	TALLYFIN_IT_URL=http://127.0.0.1:58096 go test -tags integration ./test/integration/jellyfin
//
// The tests set the server up, so it must not be one anybody uses.
// TALLYFIN_IT_RECORD=<directory> also writes redacted recordings there. The
// upgrade of a server's data to another version has its own script,
// scripts/ci/jellyfin-upgrade.sh.
package jellyfinit
