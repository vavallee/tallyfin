package ingest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
)

// pass lets time go by and everything that follows from it happen.
func pass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// pushing lets time go by while the websocket sends a snapshot every 5 s.
func (r *rig) pushing(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		pass(5 * time.Second)
		r.remote.push()
		synctest.Wait()
	}
}

func (r *rig) status() ingest.Status { return r.service.Statuses()[1] }

func (r *rig) expectOpen(t *testing.T, when string, n int) {
	t.Helper()
	if got := r.store.open(); len(got) != n {
		t.Errorf("%s: %d open plays, want %d (%+v)", when, len(got), n, got)
	}
}

// C19.
func TestIngest_RequestCountsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a", "b")

		r.pushing(time.Hour)

		got := r.remote.counts()
		if got.dials != 1 || got.polls > 61 || got.polls < 59 || got.pings != 1 {
			t.Errorf("%+v", got)
		}
		r.expectOpen(t, "after an hour", 2)
		if r.status() != ingest.Subscribed {
			t.Errorf("status %q", r.status())
		}
	})
}

// Decision 3: no state of the connection makes polling faster.
func TestIngest_PollFloorNeverBelow30sInAnyState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, func(c *ingest.Config) { c.Reconcile = time.Second })
		r.remote.play("a")
		pass(2 * time.Minute)
		for range 40 { // a websocket that keeps dropping
			r.remote.drop()
			pass(3 * time.Second)
		}
		r.remote.fail(nil, down(upstream.Unavailable), down(upstream.Unavailable))
		r.remote.drop()
		pass(5 * time.Minute)
		r.remote.unreachable(upstream.Unavailable)
		pass(5 * time.Minute)
		r.remote.fail(nil, nil, nil)
		pass(5 * time.Minute)
		for range 20 { // restarting again and again
			r.remote.send(message{event: jellyfin.Event{Type: jellyfin.MessageServerRestarting}})
			pass(7 * time.Second)
		}

		r.remote.mu.Lock()
		polls := slices.Clone(r.remote.polls)
		r.remote.mu.Unlock()
		if len(polls) < 10 {
			t.Fatalf("only %d polls", len(polls))
		}
		for i := 1; i < len(polls); i++ {
			if gap := polls[i].Sub(polls[i-1]); gap < 30*time.Second {
				t.Errorf("polls %d and %d are %s apart", i-1, i, gap)
			}
		}
	})
}

// C20, L1.
func TestIngest_DroppedWebsocketKeepsPlaysOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		r.remote.fail(nil, nil, down(upstream.Unavailable))
		r.remote.drop()
		pass(30 * time.Minute)

		r.expectOpen(t, "polling only", 1)
		if r.status() != ingest.Degraded || len(r.store.ofKind(play.Closed)) != 0 {
			t.Errorf("status %q, closed %+v", r.status(), r.store.ofKind(play.Closed))
		}
		r.remote.fail(nil, nil, nil)
		pass(2 * time.Minute)
		if r.status() != ingest.Subscribed || r.remote.open() != 1 || len(r.store.ofKind(play.Opened)) != 1 {
			t.Errorf("status %q, %d sockets, opened %d", r.status(), r.remote.open(), len(r.store.ofKind(play.Opened)))
		}
	})
}

// C20, L8: until server_down_close_after nothing is known to have stopped.
func TestIngest_ServerDownClosesAfterServerDownCloseAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(5 * time.Minute)

		r.remote.unreachable(upstream.Unavailable)
		pass(14 * time.Minute)
		r.expectOpen(t, "after 14 minutes", 1)
		pass(3 * time.Minute)

		closed := r.store.ofKind(play.Closed)
		if len(closed) != 1 || closed[0].EndReason != play.ServerDown || r.status() != ingest.Down {
			t.Fatalf("status %q, closed %+v", r.status(), closed)
		}
		r.expectOpen(t, "after 17 minutes", 0)
	})
}

func TestIngest_ReconnectBacksOffToOneAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.fail(down(upstream.Unavailable), down(upstream.Unavailable), down(upstream.Unavailable))

		pass(time.Hour)

		r.remote.mu.Lock()
		pings := slices.Clone(r.remote.pingTimes)
		r.remote.mu.Unlock()
		if r.remote.counts().dials != 0 || r.status() != ingest.Backoff {
			t.Errorf("status %q, %+v", r.status(), r.remote.counts())
		}
		// 1 s doubling to 60 s, jittered downwards by up to half.
		if len(pings) < 60 || len(pings) > 140 {
			t.Fatalf("%d attempts in an hour", len(pings))
		}
		for i := 1; i < len(pings); i++ {
			if gap := pings[i].Sub(pings[i-1]); gap < 500*time.Millisecond || gap > time.Minute {
				t.Errorf("attempts %d and %d are %s apart", i-1, i, gap)
			}
		}
	})
}

// ROADMAP.md V12.
func TestIngest_UpgradingProbesOnlyThePublicInformation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		r.remote.fail(down(upstream.ServerUpgrading), down(upstream.RateLimited), down(upstream.Unavailable))
		r.remote.drop()
		pass(2 * time.Minute)
		before := r.remote.counts()
		pass(5 * time.Minute)
		after := r.remote.counts()

		if r.status() != ingest.Upgrading || after.polls != before.polls || after.dials != before.dials ||
			after.pings-before.pings < 9 || after.pings-before.pings > 11 {
			t.Errorf("status %q, before %+v, after %+v", r.status(), before, after)
		}
		r.expectOpen(t, "while upgrading", 1)
		r.remote.fail(nil, nil, nil)
		pass(2 * time.Minute)
		if r.status() != ingest.Subscribed {
			t.Errorf("status %q", r.status())
		}
	})
}

func TestIngest_CredentialRejectedMakesNoRequestUntilTheCredentialChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		r.remote.fail(nil, down(upstream.CredentialRejected), down(upstream.CredentialRejected))
		pass(2 * time.Minute)
		before := r.remote.counts()
		pass(time.Hour)

		if r.status() != ingest.CredentialRejected || r.remote.counts() != before || r.remote.open() != 0 {
			t.Fatalf("status %q, %+v then %+v, %d sockets", r.status(), before, r.remote.counts(), r.remote.open())
		}
		// The server was last heard long ago, so its plays have ended.
		r.expectOpen(t, "after an hour", 0)

		r.remote.fail(nil, nil, nil)
		r.servers.set(servers.Server{ID: 1, UpstreamID: 11})
		pass(2 * time.Minute)
		if r.status() != ingest.Subscribed || !slices.Equal(r.upstreams(), []int64{10, 11}) {
			t.Errorf("status %q, connected to %v", r.status(), r.upstreams())
		}
	})
}

// L8.
func TestIngest_RestartAnnouncementClosesPlaysAndWaits(t *testing.T) {
	for _, announcement := range []string{jellyfin.MessageServerRestarting, jellyfin.MessageServerShuttingDown} {
		synctest.Test(t, func(t *testing.T) {
			r := start(t, nil)
			r.remote.play("a")
			r.pushing(time.Minute)
			before := r.remote.counts()

			r.remote.send(message{event: jellyfin.Event{Type: announcement}})
			pass(29 * time.Second)

			closed := r.store.ofKind(play.Closed)
			if len(closed) != 1 || closed[0].EndReason != play.ServerRestart || r.status() != ingest.Restarting ||
				r.remote.counts() != before || r.remote.open() != 0 {
				t.Errorf("%s: status %q, closed %+v, %+v then %+v", announcement, r.status(), closed, before, r.remote.counts())
			}
			pass(time.Minute)
			if r.status() != ingest.Subscribed {
				t.Errorf("%s: status %q", announcement, r.status())
			}
		})
	}
}

func TestIngest_ConnectionHistoryRecordsEachChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		pass(time.Minute)
		r.remote.unreachable(upstream.Unavailable)
		pass(10 * time.Minute)
		r.remote.fail(nil, nil, nil)
		pass(2 * time.Minute)

		got := r.store.states()
		want := []ingest.Status{ingest.Subscribed, ingest.Degraded, ingest.Down, ingest.Subscribed}
		// Between losing the websocket and the first failed poll it is degraded.
		if !slices.Equal(got, want) && !slices.Equal(got, []ingest.Status{ingest.Subscribed, ingest.Down, ingest.Subscribed}) {
			t.Errorf("history %v", got)
		}
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		for _, c := range r.store.history {
			if c.Status == ingest.Down && c.Outcome != string(upstream.Unavailable) || c.At.IsZero() {
				t.Errorf("%+v", c)
			}
		}
	})
}

// From M1.4: an unknown answer stores no new play and ends no known one.
func TestIngest_ExclusionUnknownKeepsOpenPlaysAndOpensNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		r.excluder.set(func(string) (bool, error) { return false, errors.New("database gone") })
		r.remote.play("a", "b")
		r.pushing(time.Minute)

		r.expectOpen(t, "while unknown", 1)
		if len(r.store.ofKind(play.Closed)) != 0 {
			t.Errorf("closed %+v", r.store.ofKind(play.Closed))
		}
		r.excluder.set(nil)
		r.pushing(time.Minute)
		r.expectOpen(t, "when known again", 2)
	})
}

// A user excluded while playing stops being recorded.
func TestIngest_ExclusionEndsTheOpenPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(5 * time.Minute)

		r.excluder.set(func(string) (bool, error) { return true, nil })
		r.pushing(time.Minute)

		r.expectOpen(t, "once excluded", 0)
		if len(r.store.ofKind(play.Opened)) != 1 {
			t.Errorf("opened %d", len(r.store.ofKind(play.Opened)))
		}
	})
}

// A 4.3: the first and the last document of each play.
func TestIngest_StoresTheFirstAndLastDocumentOfAPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(5 * time.Minute)
		r.remote.play()
		r.pushing(10 * time.Second)

		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		got := r.store.payloads
		if len(got) != 2 || got[0].PlayID != "1" || got[1].PlayID != "1" || got[0].SessionID != sessionID("a") ||
			got[0].Source == "" || got[1].Source != "ws" || !got[1].Received.After(got[0].Received.Add(4*time.Minute)) ||
			len(r.store.saved.Last) != 0 {
			t.Errorf("%d payloads %+v, kept %+v", len(got), got, r.store.saved.Last)
		}
	})
}

// A write that fails leaves what is stored as the truth.
func TestIngest_FailedWriteStartsAgainFromStorage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		r.store.mu.Lock()
		r.store.saveErr = errors.New("connection lost")
		r.store.mu.Unlock()
		r.pushing(2 * time.Minute)

		r.expectOpen(t, "afterwards", 1)
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		if r.store.leases != 2 || len(r.store.events) != 1 {
			t.Errorf("%d leases, %d events", r.store.leases, len(r.store.events))
		}
	})
}

func TestIngest_RemovedServerIsLetGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		pass(time.Minute)

		r.servers.remove(1)
		pass(time.Minute)

		if r.remote.open() != 0 || len(r.service.Statuses()) != 0 {
			t.Errorf("%d sockets, %v", r.remote.open(), r.service.Statuses())
		}
	})
}

// S §6 rank 10.
func TestIngest_PlaybackGauges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a", "b")
		r.pushing(time.Minute)

		got := gauges(t, r.service)

		for name, want := range map[string]float64{
			`tallyfin_streams{play_method="DirectPlay",server="1"}`:      2,
			`tallyfin_streams{play_method="Transcode",server="1"}`:       0,
			`tallyfin_ingest_connection{server="1",status="subscribed"}`: 1,
			`tallyfin_streams_without_bitrate{server="1"}`:               2,
		} {
			if got[name] != want {
				t.Errorf("%s = %v, want %v in %v", name, got[name], want, got)
			}
		}
	})
}

// The settings in force go with what is written, so that a play is grouped by
// them as it closes.
func TestIngest_BatchesCarryTheGroupingSettings(t *testing.T) {
	set := play.Grouping{On: true, ResumeTolerance: 5 * time.Minute}
	for name, c := range map[string]struct {
		tune func(*ingest.Config)
		want play.Grouping
	}{
		"as set": {func(c *ingest.Config) { c.Grouping = func(context.Context) play.Grouping { return set } }, set},
		"unset":  {nil, play.Grouping{On: true, ResumeTolerance: time.Minute}},
	} {
		synctest.Test(t, func(t *testing.T) {
			r := start(t, c.tune)
			r.remote.play("a")
			r.pushing(30 * time.Second)

			r.store.mu.Lock()
			defer r.store.mu.Unlock()
			if r.store.grouping != c.want {
				t.Errorf("%s: %+v", name, r.store.grouping)
			}
		})
	}
}
