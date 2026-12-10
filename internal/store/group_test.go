package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/store"
)

var grouping = play.Grouping{On: true, ResumeTolerance: time.Minute}

// viewing is a closed play of a 100-minute film, by minute of position.
type viewing struct {
	n           int
	item        string
	start, stop int
	watched     bool
	uncounted   bool
}

func (v viewing) instance() play.Instance {
	at := time.Date(2026, 1, 1, v.n, 0, 0, 0, time.UTC)
	return play.Instance{
		ID: fmt.Sprintf("11111111-1111-4111-8111-%012d", v.n), SessionID: "s", UserID: "u", ItemID: v.item, DeviceID: "d",
		Class: play.Movie, StartedAt: at, CreditedTo: at, StoppedAt: at.Add(time.Minute), EndReason: "stopped",
		StartPosition: time.Duration(v.start) * time.Minute, Position: time.Duration(v.stop) * time.Minute,
		Runtime: 100 * time.Minute, Watched: v.watched, Counted: !v.uncounted,
		Segment: play.Segment{Ordinal: 1, From: at},
	}
}

// groups says which play each is grouped under, by number.
const groups = `select string_agg(right(id::text, 2)::int || ':' || coalesce(right(group_id::text, 2)::int::text, '-'),
	' ' order by started_at) from play`

func save(t *testing.T, lease ingest.Lease, g play.Grouping, views ...viewing) {
	t.Helper()
	for _, v := range views {
		p := v.instance()
		err := lease.Save(t.Context(), ingest.Batch{
			Grouping: g, UserNames: map[string]string{"u": "someone"},
			Events: []play.Event{{Kind: play.Opened, Play: p}, {Kind: play.Closed, Play: p}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestGrouping_PlaysAreGroupedAsTheyClose(t *testing.T) {
	lease, pool, _ := leased(t)

	save(t, lease, grouping,
		viewing{n: 1, item: "a", start: 0, stop: 40},
		viewing{n: 2, item: "b", start: 0, stop: 10},                   // another item in between
		viewing{n: 3, item: "a", start: 40, stop: 41, uncounted: true}, // not a play
		viewing{n: 4, item: "a", start: 40, stop: 95, watched: true},
		viewing{n: 5, item: "a", start: 95, stop: 99}, // after a watched one
	)

	var got string
	if err := pool.QueryRow(t.Context(), groups).Scan(&got); err != nil || got != "1:1 2:2 3:- 4:1 5:5" {
		t.Errorf("%v %s", err, got)
	}
}

func TestRegroup_RecomputesWithCurrentSettings(t *testing.T) {
	lease, pool, _ := leased(t)
	save(t, lease, play.Grouping{},
		viewing{n: 1, item: "a", start: 0, stop: 40},
		viewing{n: 2, item: "a", start: 39, stop: 60},
		viewing{n: 3, item: "a", start: 10, stop: 20})
	read := func() (got string) {
		if err := pool.QueryRow(t.Context(), groups).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	apart := read()

	changed, err := store.NewHistory(pool).Regroup(t.Context(), grouping)
	together := read()
	again, errAgain := store.NewHistory(pool).Regroup(t.Context(), grouping)

	if apart != "1:1 2:2 3:3" || err != nil || changed != 1 || together != "1:1 2:1 3:3" || errAgain != nil || again != 0 {
		t.Errorf("%s then %s: %d %v, then %d %v", apart, together, changed, err, again, errAgain)
	}
}

func TestGrouping_LiveTVByChannelAndProgramme(t *testing.T) {
	lease, pool, _ := leased(t)
	live := func(n int, channel, programme string) {
		p := viewing{n: n, item: fmt.Sprint(n)}.instance()
		p.Class = play.LiveTV
		p.Live = &play.LiveChannel{Channel: channel, Program: &play.Program{Title: programme}}
		if err := lease.Save(t.Context(), ingest.Batch{Grouping: grouping, UserNames: map[string]string{"u": "someone"},
			Events: []play.Event{{Kind: play.Opened, Play: p}, {Kind: play.Closed, Play: p}}}); err != nil {
			t.Fatal(err)
		}
	}

	live(1, "one", "news")
	live(2, "one", "film")
	live(3, "one", "news")
	live(4, "two", "news")

	var got string
	if err := pool.QueryRow(t.Context(), groups).Scan(&got); err != nil || got != "1:1 2:2 3:1 4:4" {
		t.Errorf("%v %s", err, got)
	}
}

func TestHistory_DeleteRemovesEndedPlaysWithWhatHangsFromThem(t *testing.T) {
	lease, pool, server := leased(t)
	save(t, lease, grouping, viewing{n: 1, item: "a", start: 0, stop: 40}, viewing{n: 2, item: "a", start: 40, stop: 60})
	first, second := viewing{n: 1}.instance().ID, viewing{n: 2}.instance().ID
	exec(t, pool, `update play set state = 'open', stopped_at = null where id = '`+second+`'`)
	exec(t, pool, fmt.Sprintf(`insert into raw_payload (server_id, source, message_type, play_id, document, payload_hash)
		values (%d, 'ws', 'Sessions', '%s', '{}', 'x')`, server, first))

	deleted, err := store.NewHistory(pool).Delete(t.Context(), []string{first, second, playID})

	if err != nil || deleted != 1 || count(t, pool, "play") != 1 || count(t, pool, "raw_payload") != 0 {
		t.Errorf("%d %v: %d plays, %d payloads", deleted, err, count(t, pool, "play"), count(t, pool, "raw_payload"))
	}
}

// A deleted play may still be known to a worker, which could rejoin it. What it
// writes about the play must not stop ingest.
func TestIngestLease_AWriteAboutADeletedPlayDoesNotFail(t *testing.T) {
	lease, pool, _ := leased(t)
	v := viewing{n: 1, item: "a", start: 0, stop: 40}
	save(t, lease, grouping, v)
	if _, err := store.NewHistory(pool).Delete(t.Context(), []string{v.instance().ID}); err != nil {
		t.Fatal(err)
	}
	p := v.instance()
	p.StoppedAt, p.Participants = time.Time{}, []string{"other"}
	p.Segment = play.Segment{Ordinal: 2, From: p.StartedAt, Projection: play.Projection{
		PlayMethod: "DirectPlay", Video: &play.Selected{Decision: "direct_play"},
	}}
	change := &play.StreamChange{At: p.StartedAt, Cause: "rejoin", Previous: v.instance().Segment}

	err := lease.Save(t.Context(), ingest.Batch{
		Saved:    ingest.Saved{State: play.State{Open: []play.Instance{p}}},
		Events:   []play.Event{{Kind: play.Rejoined, Play: p}, {Kind: play.Restreamed, Play: p, Change: change}},
		Payloads: []ingest.Payload{{PlayID: p.ID, Document: ingest.Document{Source: "ws", Body: []byte(`{}`), Received: p.StartedAt}}},
	})

	if err != nil || count(t, pool, "play") != 0 || count(t, pool, "play_stream") != 0 {
		t.Errorf("%v: %d plays", err, count(t, pool, "play"))
	}
}
