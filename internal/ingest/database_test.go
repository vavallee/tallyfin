package ingest_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// The tests of this file run against PostgreSQL and the fake Jellyfin over
// HTTP. What the fake shows is pushed to the websocket at once.

type object = map[string]any

var (
	userOne, userTwo = fixture.ID(1), fixture.ID(2)
	film             = fixture.ID(100)
)

const viewerAddress = "198.51.100.23"

// viewing is a session of a user playing the film, checked in now.
func viewing(user, name string, position time.Duration) object {
	return object{
		"Id": "session-" + name, "UserId": user, "UserName": name, "DeviceId": "device-" + name,
		"DeviceName": "device of " + name, "DeviceType": "TV", "Client": "Synthetic Client", "ApplicationVersion": "2.1",
		"RemoteEndPoint": viewerAddress, "LastPlaybackCheckIn": time.Now().UTC().Format(time.RFC3339Nano),
		"PlayState": object{
			"PlayMethod": "DirectPlay", "PositionTicks": position.Nanoseconds() / 100, "MediaSourceId": film,
			"AudioStreamIndex": 1,
		},
		"NowPlayingItem": object{
			"Id": film, "Name": "Pilot", "Type": "Episode", "SeriesName": "A show", "SeasonName": "Specials",
			"IndexNumber": 0, "ParentIndexNumber": 0, "ProductionYear": 2001, "RunTimeTicks": 36_000_000_000,
			"MediaStreams": []object{
				{"Index": 0, "Type": "Video", "Codec": "h264", "Width": 1920, "Height": 1080},
				{"Index": 1, "Type": "Audio", "Codec": "aac", "Channels": 2},
			},
		},
		"Capabilities": object{"DeviceProfile": object{"Name": "profile-bulk"}},
	}
}

// transcoding is the same session once the server transcodes it.
func transcoding(session object) object {
	session["PlayState"].(object)["PlayMethod"] = "Transcode"
	session["TranscodingInfo"] = object{
		"Container": "ts", "VideoCodec": "hevc", "AudioCodec": "aac", "IsVideoDirect": false, "IsAudioDirect": true,
		"Bitrate": 4_000_000, "TranscodeReasons": []string{"VideoCodecNotSupported"},
	}
	return session
}

type install struct {
	t        *testing.T
	pool     *pgxpool.Pool
	fake     *fake.Fake
	servers  *servers.Service
	manager  *outbound.Manager
	excluder ingest.Excluder
	server   int64
}

func newInstall(t *testing.T) *install {
	t.Helper()
	in := &install{t: t, pool: testdb.New(t), fake: fake.New(fake.Options{})}
	t.Cleanup(in.fake.Close)
	secrets, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	upstreams := store.NewUpstreams(in.pool)
	in.manager, err = outbound.NewManager(outbound.ManagerConfig{
		Registry: upstreams, States: upstreams, Secrets: secrets, MACs: macs, InstallID: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	in.servers = servers.New(store.NewServers(in.pool), upstreams, in.manager, secrets)
	added, err := in.servers.Add(t.Context(), servers.Input{URL: in.fake.URL(), APIKey: fake.APIKey})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	in.server = added.ID
	in.excluder = serversync.New(store.NewDirectory(in.pool), in.servers, in.manager,
		func(context.Context, string, []byte) (bool, error) { return true, nil })
	return in
}

type process struct {
	service *ingest.Service
	stop    func()
}

// run starts what one Tallyfin process runs. Stopping it writes nothing, as a
// kill would not.
func (in *install) run(tune func(*ingest.Config)) process {
	in.t.Helper()
	cfg := ingest.Config{
		Servers: in.servers, Store: store.NewIngest(in.pool), Excluder: in.excluder, InstallID: "test",
		KeepAddresses: true, Logger: slog.New(slog.DiscardHandler), Supervise: 20 * time.Millisecond,
		Connect: func(s servers.Server) ingest.Connection {
			return ingest.Jellyfin(jellyfin.New(in.manager, s.UpstreamID))
		},
	}
	if tune != nil {
		tune(&cfg)
	}
	service := ingest.New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(ctx)
	}()
	stop := func() {
		cancel()
		<-done
	}
	in.t.Cleanup(stop)
	return process{service, stop}
}

// started is a process that has read the server.
func (in *install) started(tune func(*ingest.Config)) process {
	in.t.Helper()
	p := in.run(tune)
	in.until("subscribed", func() bool { return p.service.Statuses()[in.server] == ingest.Subscribed })
	return p
}

func (in *install) until(what string, done func() bool) {
	in.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); {
		if time.Now().After(deadline) {
			in.t.Fatalf("never %s: %s", what, testdb.Snapshot(in.t, in.pool))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// show makes the fake's sessions these and pushes them.
func (in *install) show(sessions ...object) {
	in.t.Helper()
	body, err := json.Marshal(append([]object{}, sessions...))
	if err != nil {
		in.t.Fatal(err)
	}
	in.fake.Script(fake.Step{Recorded: body})
	if _, _, err := in.fake.Advance(in.t.Context()); err != nil {
		in.t.Fatal(err)
	}
}

// rows is a query's rows as lines of text.
func (in *install) rows(sql string) string {
	in.t.Helper()
	var out string
	err := in.pool.QueryRow(in.t.Context(),
		`select coalesce(string_agg(t::text, ' ' order by t::text), '') from (`+sql+`) t`).Scan(&out)
	if err != nil {
		in.t.Fatal(err)
	}
	return out
}

func (in *install) await(sql, want string) {
	in.t.Helper()
	in.until(want+" from "+sql, func() bool { return in.rows(sql) == want })
}

func (in *install) exec(sql string, args ...any) {
	in.t.Helper()
	if _, err := in.pool.Exec(in.t.Context(), sql, args...); err != nil {
		in.t.Fatal(err)
	}
}

const (
	plays  = `select state, end_reason from play`
	handle = `select count(*) from play`
)

func TestIngest_StoresAPlayWithItsSegmentsAndPayloads(t *testing.T) {
	in := newInstall(t)
	in.started(nil)

	in.show(viewing(userOne, "one", time.Minute))
	in.await(plays, "(open,)")
	in.show(transcoding(viewing(userOne, "one", 2*time.Minute)))
	in.await(`select count(*) from stream_change`, "(1)")
	in.show()
	in.await(plays, "(closed,stopped)")

	for sql, want := range map[string]string{
		`select u.name, p.jellyfin_session_id, p.jellyfin_item_id, p.title, p.media_source_id, p.class, p.client,
			p.client_version, p.device_name, p.device_id, p.device_type, p.source, p.initial_play_method, p.counted
			from play p join jellyfin_user u on u.id = p.user_id`: `(one,session-one,` + film + `,Pilot,` + film +
			`,episode,"Synthetic Client",2.1,"device of one",device-one,TV,live,DirectPlay,f)`,
		// Season 0 and episode 0 are numbers, not absences (M1.5).
		`select title_snapshot->'index', title_snapshot->'parentIndex', title_snapshot->>'seriesName' from play`: `(0,0,"A show")`,
		`select host(remote_address), network_class, start_position_ticks, final_position_ticks, max_position_ticks,
			runtime_ticks from play`: `(` + viewerAddress + `,wan,600000000,1200000000,1200000000,36000000000)`,
		`select started_at < stopped_at, play_ms > 0, play_ms + paused_ms + unobserved_ms > 0, percent > 3,
			watched, watched_rule is not null from play`: `(t,t,t,t,f,t)`,
		`select kind, segment, decision, delivered->>'codec', valid_to is not null from play_stream`: `(audio,1,direct_play,aac,t) (audio,2,copy,aac,t) (video,1,direct_play,h264,t) (video,2,transcode,hevc,t)`,
		`select a.valid_to = b.valid_from, b.valid_to = p.stopped_at from play_stream a
			join play_stream b on b.play_id = a.play_id and b.kind = a.kind and b.segment = 2
			join play p on p.id = a.play_id where a.segment = 1 and a.kind = 'video'`: `(t,t)`,
		`select transcode_reasons, source->>'codec' from play_stream where segment = 2 and kind = 'video'`: `({VideoCodecNotSupported},h264)`,
		`select cause, position_ticks, changes @> '[{"field":"play_method","before":"DirectPlay","after":"Transcode"}]'
			from stream_change`: `(play_method,1200000000,t)`,
		// The first, the changed and the last, which is the changed one again.
		`select source, message_type, session_id, play_id = (select id from play) from raw_payload`: `(ws,Sessions,session-one,t) (ws,Sessions,session-one,t)`,
		`select count(*) from raw_payload where document::text like '%profile-bulk%'`:               `(0)`,
	} {
		if got := in.rows(sql); got != want {
			t.Errorf("%s\n got %s\nwant %s", sql, got, want)
		}
	}
}

// A 5.2: open plays are rows, so a crash loses nothing.
func TestIngest_CrashMidPlayResumes(t *testing.T) {
	in := newInstall(t)
	first := in.started(nil)
	in.show(viewing(userOne, "one", time.Minute))
	in.await(plays, "(open,)")
	id := in.rows(`select id from play`)
	first.stop()

	second := in.started(nil)
	in.show(viewing(userOne, "one", 2*time.Minute))
	in.await(`select final_position_ticks from play`, "(1200000000)")

	if in.rows(`select id from play`) != id || in.rows(plays) != "(open,)" {
		t.Errorf("the play did not continue: %s %s", in.rows(`select id from play`), in.rows(plays))
	}
	if in.rows(`select unobserved_ms > 0 from play`) != "(t)" {
		t.Error("the time nothing was running is not unobserved")
	}
	second.stop()

	// It ended while nothing was running.
	in.show()
	in.started(nil)
	in.await(plays, "(closed,tallyfin_restart)")
	if in.rows(handle) != "(1)" {
		t.Errorf("plays %s", in.rows(handle))
	}
}

func TestIngest_TwoReplicasOneWriterPerServer(t *testing.T) {
	in := newInstall(t)
	first := in.started(nil)
	second := in.run(nil)
	time.Sleep(200 * time.Millisecond) // ten times its supervise interval

	in.show(viewing(userOne, "one", time.Minute))
	in.await(plays, "(open,)")

	if in.fake.Count("GET /socket") != 1 || in.fake.Count("GET /Sessions") != 1 || len(second.service.Statuses()) != 0 {
		t.Errorf("%d sockets, %d polls, the second holds %v",
			in.fake.Count("GET /socket"), in.fake.Count("GET /Sessions"), second.service.Statuses())
	}

	first.stop()
	in.until("taken over", func() bool { return second.service.Statuses()[in.server] == ingest.Subscribed })
	in.show(viewing(userOne, "one", 2*time.Minute))
	in.await(`select state, final_position_ticks from play`, "(open,1200000000)")
}

// TM §8, from M1.4.
func TestExclusion_ExcludedUserNotStoredAnywhere(t *testing.T) {
	in := newInstall(t)
	in.exec(`insert into jellyfin_user (server_id, jellyfin_user_id, name, excluded) values ($1, $2, 'two', true)`,
		in.server, userTwo)
	in.started(nil)

	private := viewing(userTwo, "private", time.Minute)
	private["RemoteEndPoint"] = "203.0.113.77"
	shared := viewing(userOne, "one", time.Minute)
	shared["AdditionalUsers"] = []object{{"UserId": userTwo, "UserName": "private"}}
	in.show(private, shared)
	in.await(plays, "(open,)")
	in.show()
	in.await(plays, "(closed,stopped)")

	everything := testdb.Snapshot(t, in.pool)
	for _, absent := range []string{"203.0.113.77", "session-private", "device-private", "device of private"} {
		if strings.Contains(everything, absent) {
			t.Errorf("%q is stored", absent)
		}
	}
	if got := in.rows(`select count(*) from play_participant`); got != "(0)" {
		t.Errorf("participants %s", got)
	}
	// The directory keeps the user it was told to exclude, and nothing else of them.
	if got := strings.Count(everything, userTwo); got != 1 {
		t.Errorf("the excluded user's id appears %d times:\n%s", got, everything)
	}
}

func TestRawPayload_ExcludedUserNeverStored(t *testing.T) {
	in := newInstall(t)
	in.exec(`insert into jellyfin_user (server_id, jellyfin_user_id, name, keep_history) values ($1, $2, 'two', false)`,
		in.server, userTwo)
	in.started(nil)

	in.show(viewing(userTwo, "private", time.Minute), viewing(userOne, "one", time.Minute))
	in.await(plays, "(open,)")

	if got := in.rows(`select session_id from raw_payload`); got != "(session-one)" {
		t.Errorf("payloads of %s", got)
	}
}

// L17.
func TestIngest_ParticipantsAreStored(t *testing.T) {
	in := newInstall(t)
	in.started(nil)

	shared := viewing(userOne, "one", time.Minute)
	shared["AdditionalUsers"] = []object{{"UserId": userTwo, "UserName": "two"}}
	in.show(shared)

	in.await(`select u.name from play_participant p join jellyfin_user u on u.id = p.user_id`, "(two)")
}

// From M0.13.
func TestIngest_NoAddressStoredWhenSwitchedOff(t *testing.T) {
	in := newInstall(t)
	in.started(func(c *ingest.Config) { c.KeepAddresses = false })

	in.show(viewing(userOne, "one", time.Minute))
	in.await(plays, "(open,)")

	if got := testdb.Snapshot(t, in.pool); strings.Contains(got, viewerAddress) {
		t.Errorf("the address is stored:\n%s", got)
	}
	if got := in.rows(`select remote_address is null, network_class from play`); got != "(t,wan)" {
		t.Errorf("%s", got)
	}
}

// A client names its own device, and PostgreSQL stores no NUL.
func TestIngest_NULCharacterFromAClientDoesNotStopIngest(t *testing.T) {
	in := newInstall(t)
	in.started(nil)

	odd := viewing(userOne, "one", time.Minute)
	odd["DeviceName"] = "a\x00b"
	odd["NowPlayingItem"].(object)["Name"] = "ti\x00tle"
	odd["PlayState"].(object)["MediaSourceId"] = "so\x00urce"
	in.show(odd)

	in.await(`select device_name, title, media_source_id from play`, "(ab,title,source)")
}

func TestIngest_LeaseWritesNothingOnceItsConnectionIsGone(t *testing.T) {
	in := newInstall(t)
	leases := store.NewIngest(in.pool)
	held, ok, err := leases.Lease(t.Context(), in.server)
	if !ok || err != nil {
		t.Fatalf("Lease: %v %v", ok, err)
	}
	defer held.Release()
	if _, ok, err := leases.Lease(t.Context(), in.server); ok || err != nil {
		t.Fatalf("a second lease: %v %v", ok, err)
	}

	// As a failover or an operator would end it.
	in.exec(`select pg_terminate_backend(pid) from pg_stat_activity
		where application_name = 'tallyfin-ingest' and pid <> pg_backend_pid()`)

	if err := held.Save(t.Context(), ingest.Batch{}); err == nil {
		t.Error("a write after the lease was lost succeeded")
	}
	in.until("leased again", func() bool {
		again, ok, err := leases.Lease(t.Context(), in.server)
		if ok {
			again.Release()
		}
		return ok && err == nil
	})
}
