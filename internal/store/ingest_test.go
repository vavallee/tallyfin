package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

const playID = "11111111-1111-4111-8111-111111111111"

// leased is a server with a lease on it.
func leased(t *testing.T) (ingest.Lease, *pgxpool.Pool, int64) {
	t.Helper()
	pool := testdb.New(t)
	exec(t, pool, `insert into upstream (kind, base_url) values ('jellyfin', 'http://jellyfin.test')`)
	exec(t, pool, `insert into server (upstream_id, name, jellyfin_system_id) select id, 's', 'sys' from upstream`)
	var server int64
	if err := pool.QueryRow(t.Context(), `select id from server`).Scan(&server); err != nil {
		t.Fatal(err)
	}
	lease, ok, err := store.NewIngest(pool).Lease(t.Context(), server)
	if err != nil || !ok {
		t.Fatalf("Lease: %v %v", ok, err)
	}
	t.Cleanup(lease.Release)
	return lease, pool, server
}

func count(t *testing.T, pool *pgxpool.Pool, table string) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `select count(*) from `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func opened(at time.Time) play.Instance {
	return play.Instance{
		ID: playID, SessionID: "s", UserID: "u", ItemID: "i", DeviceID: "d", Class: play.Movie, StartedAt: at,
		CreditedTo: at, Segment: play.Segment{Ordinal: 1, From: at, Projection: play.Projection{PlayMethod: "DirectPlay"}},
	}
}

func TestIngestLease_SaveLoadsWhatItWrote(t *testing.T) {
	lease, pool, _ := leased(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p := opened(at)
	saved := ingest.Saved{State: play.State{Open: []play.Instance{p}, LastSnapshot: at}, Last: map[string]ingest.Document{
		playID: {Source: "ws", SessionID: "s", Body: json.RawMessage(`{"Id":"s"}`), Received: at},
	}}

	err := lease.Save(t.Context(), ingest.Batch{
		Saved: saved, Events: []play.Event{{Kind: play.Opened, Play: p}},
		Descriptions: map[string]ingest.Description{playID: {Title: "A film", UserName: "someone"}},
		UserNames:    map[string]string{"u": "someone"},
		Payloads:     []ingest.Payload{{PlayID: playID, Document: saved.Last[playID]}, {PlayID: playID, Document: saved.Last[playID]}},
	})
	loaded, loadErr := lease.Load(t.Context())

	if err != nil || loadErr != nil || len(loaded.State.Open) != 1 || loaded.State.Open[0].ID != playID ||
		string(loaded.Last[playID].Body) != `{"Id":"s"}` {
		t.Errorf("save %v, load %v: %+v", err, loadErr, loaded)
	}
	// The same document twice is stored once.
	if count(t, pool, "play") != 1 || count(t, pool, "raw_payload") != 1 || count(t, pool, "jellyfin_user") != 1 {
		t.Errorf("%d plays, %d payloads", count(t, pool, "play"), count(t, pool, "raw_payload"))
	}
}

// One transaction: a batch that fails leaves nothing of itself.
func TestIngestLease_SaveIsOneTransaction(t *testing.T) {
	lease, pool, _ := leased(t)
	at := time.Now()
	p := opened(at)
	change := play.Event{Kind: play.Restreamed, Play: p, Change: &play.StreamChange{At: at, Cause: "not a cause"}}

	err := lease.Save(t.Context(), ingest.Batch{
		Saved:  ingest.Saved{State: play.State{Open: []play.Instance{p}}},
		Events: []play.Event{{Kind: play.Opened, Play: p}, change},
	})

	if err == nil || count(t, pool, "play") != 0 || count(t, pool, "ingest_state") != 0 || count(t, pool, "jellyfin_user") != 0 {
		t.Errorf("%v: %d plays", err, count(t, pool, "play"))
	}
}

func TestIngestLease_LoadOfAServerNeverWrittenIsEmpty(t *testing.T) {
	lease, _, _ := leased(t)

	loaded, err := lease.Load(t.Context())

	if err != nil || len(loaded.State.Open) != 0 || loaded.Last != nil {
		t.Errorf("%v %+v", err, loaded)
	}
}

func TestIngestLease_ConnectionHistory(t *testing.T) {
	lease, pool, _ := leased(t)

	err := lease.Connected(t.Context(), ingest.Change{Status: ingest.Down, Outcome: "unavailable", At: time.Now()})
	err2 := lease.Connected(t.Context(), ingest.Change{Status: ingest.Subscribed, At: time.Now()})

	var down, none string
	scan := pool.QueryRow(t.Context(), `select
		(select status || ':' || outcome from ingest_connection where status = 'down'),
		(select coalesce(outcome, 'null') from ingest_connection where status = 'subscribed')`)
	if err != nil || err2 != nil || scan.Scan(&down, &none) != nil || down != "down:unavailable" || none != "null" {
		t.Errorf("%v %v %q %q", err, err2, down, none)
	}
}

func TestIngestLease_OneHolderForEachServer(t *testing.T) {
	lease, pool, server := leased(t)
	ingestStore := store.NewIngest(pool)

	_, second, err := ingestStore.Lease(t.Context(), server)
	lease.Release()
	again, third, errAgain := ingestStore.Lease(t.Context(), server)
	if third {
		defer again.Release()
	}

	if second || err != nil || !third || errAgain != nil {
		t.Errorf("while held: %v %v, once released: %v %v", second, err, third, errAgain)
	}
}

// Retention cuts a play's address; the next write must not put it back.
func TestIngestLease_SaveKeepsAnAddressRetentionCut(t *testing.T) {
	lease, pool, _ := leased(t)
	at := time.Now()
	p := opened(at)
	p.RemoteAddress = "192.0.2.77"
	batch := ingest.Batch{
		Saved: ingest.Saved{State: play.State{Open: []play.Instance{p}}}, Events: []play.Event{{Kind: play.Opened, Play: p}},
	}
	if err := lease.Save(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `update play set remote_address = '192.0.2.0/24', address_truncated_at = now()`)

	batch.Events = nil
	if err := lease.Save(t.Context(), batch); err != nil {
		t.Fatal(err)
	}

	var got string
	if err := pool.QueryRow(t.Context(), `select remote_address::text from play`).Scan(&got); err != nil || got != "192.0.2.0/24" {
		t.Errorf("%q %v", got, err)
	}
}

func selected(index int, codec string, decision play.Decision) *play.Selected {
	return &play.Selected{
		Source:    &play.SourceStream{Index: index, Codec: codec},
		Decision:  decision,
		Delivered: play.Delivered{Codec: codec},
	}
}

// valid_to of a segment is the next change or the end of the play, whichever
// is earlier; a play that ended at its last check-in is cut to then.
func TestIngestLease_SegmentsAreCutWhereTheyEnd(t *testing.T) {
	lease, pool, _ := leased(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	first := opened(at)
	first.Participants = []string{"guest"}
	first.Segment.Video, first.Segment.Audio = selected(0, "h264", play.DirectPlay), selected(1, "aac", play.DirectPlay)
	save := func(state play.State, events ...play.Event) {
		t.Helper()
		batch := ingest.Batch{
			Saved: ingest.Saved{State: state}, Events: events, UserNames: map[string]string{"guest": "a guest"},
			Descriptions: map[string]ingest.Description{playID: {Title: "A film"}},
		}
		if err := lease.Save(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	second := first
	changeAt := at.Add(time.Minute)
	second.Segment = play.Segment{Ordinal: 2, From: changeAt, Projection: play.Projection{
		PlayMethod: "Transcode", TranscodeReasons: []string{"AudioCodecNotSupported"},
		Video: selected(0, "h264", play.DirectPlay), Audio: selected(1, "aac", play.Transcoded),
		Subtitle: &play.Selected{Decision: play.NoStream},
	}}
	closed := second
	earlier := at.Add(30 * time.Second)

	save(play.State{Open: []play.Instance{first}}, play.Event{Kind: play.Opened, Play: first})
	save(play.State{Open: []play.Instance{second}}, play.Event{Kind: play.Restreamed, Play: second, Change: &play.StreamChange{
		At: changeAt, Position: time.Minute, Cause: play.CauseAudio, Previous: first.Segment,
		Fields: []play.FieldChange{{Field: "audio_decision", Before: "direct_play", After: "transcode"}},
	}})
	// Ends before the second segment began: both segments are cut to it.
	closed.StoppedAt, closed.EndReason = earlier, play.Stopped
	save(play.State{}, play.Event{Kind: play.Closed, Play: closed})

	var rows, participants string
	err := pool.QueryRow(t.Context(), `select
		(select string_agg(kind || segment || ':' || decision || ':' || (valid_from = $1)::text || ':' ||
			(valid_to = $1)::text, ' ' order by kind, segment) from play_stream),
		(select string_agg(u.name, ',') from play_participant pp join jellyfin_user u on u.id = pp.user_id)`, earlier).
		Scan(&rows, &participants)
	want := "audio1:direct_play:false:true audio2:transcode:true:true subtitle2:none:true:true video1:direct_play:false:true video2:direct_play:true:true"
	if err != nil || rows != want || participants != "a guest" || count(t, pool, "stream_change") != 1 {
		t.Errorf("%v\n got %s\nwant %s\nparticipants %s", err, rows, want, participants)
	}
}

func TestLinks_AnAccountsLinkedUsersByServer(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	pool, app := schema.Pool(t, testdb.RoleOwner), schema.Pool(t, testdb.RoleApp)
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into upstream (id, kind, base_url) overriding system value values (1, 'jellyfin', 'http://jellyfin.invalid'), (2, 'jellyfin', 'http://other.invalid')`)
	exec(`insert into server (id, upstream_id, name, jellyfin_system_id) overriding system value values (1, 1, 's', 'sys'), (2, 2, 't', 'sys2')`)
	exec(`insert into jellyfin_user (id, server_id, jellyfin_user_id, name) overriding system value
		values (1, 1, 'a', 'a'), (2, 1, 'b', 'b'), (3, 2, 'c', 'c')`)
	exec(`insert into account (id, role, display_name) overriding system value values (1, 'user', 'one'), (2, 'user', 'two')`)
	exec(`insert into account_jellyfin_user (account_id, user_id) values (1, 1), (1, 3), (2, 2)`)

	got, err := store.NewLinks(app).Linked(ctx, 1)
	none, noneErr := store.NewLinks(app).Linked(ctx, 99)

	if err != nil || len(got) != 2 || !got[1]["a"] || got[1]["b"] || !got[2]["c"] {
		t.Errorf("account 1: %v, %v", got, err)
	}
	if noneErr != nil || len(none) != 0 {
		t.Errorf("an account with no links: %v, %v", none, noneErr)
	}
}

// M1.10: until the catalogue and library rules of M3.5, a user may see the art
// of an item one of their linked users has played.
func TestLinks_WhetherAnAccountsUsersPlayedAnItem(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	pool, app := schema.Pool(t, testdb.RoleOwner), schema.Pool(t, testdb.RoleApp)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`insert into upstream (id, kind, base_url) overriding system value values (1, 'jellyfin', 'http://jellyfin.invalid'), (2, 'jellyfin', 'http://other.invalid')`)
	exec(`insert into server (id, upstream_id, name, jellyfin_system_id) overriding system value values (1, 1, 's', 'sys'), (2, 2, 't', 'sys2')`)
	exec(`insert into jellyfin_user (id, server_id, jellyfin_user_id, name) overriding system value values (1, 1, 'a', 'a'), (2, 1, 'b', 'b')`)
	exec(`insert into account (id, role, display_name) overriding system value values (1, 'user', 'one')`)
	exec(`insert into account_jellyfin_user (account_id, user_id) values (1, 1)`)
	exec(`insert into play (server_id, user_id, title, jellyfin_item_id, started_at, last_observed_at, source)
		values (1, 1, 'mine', 'mine', now(), now(), 'live'), (1, 2, 'theirs', 'theirs', now(), now(), 'live')`)
	links := store.NewLinks(app)

	for _, c := range []struct {
		account, server int64
		item            string
		want            bool
	}{{1, 1, "mine", true}, {1, 1, "theirs", false}, {1, 2, "mine", false}, {1, 1, "none", false}, {2, 1, "mine", false}} {
		got, err := links.Played(t.Context(), c.account, c.server, c.item)
		if err != nil || got != c.want {
			t.Errorf("%+v: %v %v", c, got, err)
		}
	}
}

// M1.12: live activity shows a user's friendly name and whether it is archived.
func TestLinks_HowAUserIsShown(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	pool, app := schema.Pool(t, testdb.RoleOwner), schema.Pool(t, testdb.RoleApp)
	for _, sql := range []string{
		`insert into upstream (id, kind, base_url) overriding system value values (1, 'jellyfin', 'http://jellyfin.invalid')`,
		`insert into server (id, upstream_id, name, jellyfin_system_id) overriding system value values (1, 1, 's', 'sys')`,
		`insert into jellyfin_user (server_id, jellyfin_user_id, name, friendly_name, archived_at)
			values (1, 'a', 'ann', 'Ann B', now()), (1, 'b', 'bob', null, null)`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	links := store.NewLinks(app)

	for user, want := range map[string]struct {
		name     string
		archived bool
	}{"a": {"Ann B", true}, "b": {"", false}, "nobody": {"", false}} {
		name, archived, err := links.Label(t.Context(), 1, user)
		if err != nil || name != want.name || archived != want.archived {
			t.Errorf("%s: %q, %v, %v", user, name, archived, err)
		}
	}
}
