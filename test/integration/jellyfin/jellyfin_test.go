//go:build integration

package jellyfinit

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
)

func client(t *testing.T) *jellyfin.Client {
	t.Helper()
	return jellyfin.New(shared.manager(t, shared.apiKey), 1)
}

func sessionOf(sessions []jellyfin.Session, user string) (jellyfin.Session, bool) {
	i := slices.IndexFunc(sessions, func(s jellyfin.Session) bool { return s.UserName == user && s.NowPlayingItem != nil })
	if i < 0 {
		return jellyfin.Session{}, false
	}
	return sessions[i], true
}

// awaitSession polls GET /Sessions until the user's playing session passes want.
func awaitSession(t *testing.T, c *jellyfin.Client, user string, want func(jellyfin.Session) bool) jellyfin.Session {
	t.Helper()
	var found jellyfin.Session
	ctx := within(t, time.Minute)
	err := poll(ctx, "the session of "+user, func() (bool, error) {
		sessions, err := c.Sessions(ctx)
		s, ok := sessionOf(sessions, user)
		found = s
		return ok && want(s), err
	})
	if err != nil {
		t.Fatalf("%v: %+v", err, found)
	}
	return found
}

// pushesToAPIKeys reports whether the server sends session snapshots to an API
// key. 10.10.7 reads the key's user before asking whether it is a key, so
// SessionsStart throws and no snapshot ever comes (ROADMAP.md V13).
func pushesToAPIKeys() bool { return shared.version.AtLeast(10, 11) }

// filtersBySaveDate reports whether minDateLastSaved narrows the answer to an
// API key; 10.10 and 10.11 return everything.
func filtersBySaveDate() bool { return shared.version.AtLeast(12, 0) }

func TestIntegration_BeforeJellyfin1011AnAPIKeyHasNoSnapshots(t *testing.T) {
	if pushesToAPIKeys() {
		t.Skip("snapshots are pushed from 10.11")
	}
	c := client(t)
	subscription, err := c.Subscribe(within(t, 10*time.Second), time.Second)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(func() { _ = subscription.Close() })

	shared.play(t, "bob", shared.item(t, smallMovie), "DirectPlay").progress(t, time.Minute)

	// Polling sees the play; the subscription says nothing of it.
	awaitSession(t, c, "bob", func(jellyfin.Session) bool { return true })
	event, err := subscription.Next(within(t, 8*time.Second))
	if err == nil && event.Type == jellyfin.MessageSessions {
		t.Errorf("a snapshot arrived: %+v. Update pushesToAPIKeys and the documents", event)
	}
}

func TestIntegration_APIKeySubscribesAndSeesASimulatedPlay(t *testing.T) {
	if !pushesToAPIKeys() {
		t.Skip("no snapshots for an API key before 10.11")
	}
	c := client(t)
	what := shared.item(t, smallMovie)
	ctx := within(t, 30*time.Second)
	subscription, err := c.Subscribe(ctx, time.Second)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(func() { _ = subscription.Close() })

	p := shared.play(t, "bob", what, "DirectPlay")
	p.progress(t, time.Minute)

	for {
		event, err := subscription.Next(ctx)
		if err != nil {
			t.Fatalf("no snapshot showed the play: %v", err)
		}
		s, ok := sessionOf(event.Sessions, "bob")
		if ok && s.PlayState.PositionTicks == time.Minute.Nanoseconds()/100 {
			if s.NowPlayingItem.ID != what.ID || s.Client != playerName || s.DeviceID != p.device ||
				s.LastPlaybackCheckIn.IsZero() || s.RemoteEndPoint == "" {
				t.Errorf("%+v", s)
			}
			return
		}
	}
}

func TestIntegration_TranscodeIsReported(t *testing.T) {
	c := client(t)
	p := shared.play(t, "carol", shared.item(t, largeMovie), "Transcode")
	p.transcode(t)

	s := awaitSession(t, c, "carol", func(s jellyfin.Session) bool {
		p.progress(t, 10*time.Second)
		// The server calls a play direct until it has seen the transcode and
		// had a report since.
		return s.TranscodingInfo != nil && s.TranscodingInfo.VideoCodec != "" && s.PlayState.PlayMethod == "Transcode"
	})

	if !strings.EqualFold(s.TranscodingInfo.VideoCodec, "h264") || s.TranscodingInfo.IsVideoDirect {
		t.Errorf("%+v %+v", s.PlayState, s.TranscodingInfo)
	}
}

func TestIntegration_WrongKeyIsRejected(t *testing.T) {
	c := jellyfin.New(shared.manager(t, strings.Repeat("0", 32)), 1)
	ctx := within(t, 30*time.Second)

	_, users := c.Users(ctx)
	_, socket := c.Subscribe(ctx, time.Second)

	for name, err := range map[string]error{"users": users, "socket": socket} {
		if got := outbound.OutcomeOf(err); got != upstream.CredentialRejected {
			t.Errorf("%s: %q (%v)", name, got, err)
		}
	}
}

func TestIntegration_ContractEveryClientCall(t *testing.T) {
	c := client(t)
	what := shared.item(t, smallMovie)
	shared.play(t, "bob", what, "DirectPlay")
	playing := awaitSession(t, c, "bob", func(jellyfin.Session) bool { return true })
	ctx := within(t, time.Minute)

	t.Run("server", func(t *testing.T) { checkServer(ctx, t, c) })
	t.Run("users and libraries", func(t *testing.T) { checkUsersAndLibraries(ctx, t, c) })
	t.Run("catalogue", func(t *testing.T) { checkCatalogue(ctx, t, c) })
	t.Run("image", func(t *testing.T) { checkImage(ctx, t, c, what.ID) })
	t.Run("commands", func(t *testing.T) {
		if err := c.Message(ctx, playing.ID, "Notice", "synthetic message", time.Second); err != nil {
			t.Errorf("Message: %v", err)
		}
		if err := c.Stop(ctx, playing.ID); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})
}

func checkServer(ctx context.Context, t *testing.T, c *jellyfin.Client) {
	t.Helper()
	public, errPublic := c.PublicInfo(ctx)
	tested, errTest := c.TestConnection(ctx)
	info, errInfo := c.Info(ctx)
	thresholds, errThresholds := c.Configuration(ctx)
	_, errNetwork := c.Network(ctx)
	for _, err := range []error{errPublic, errTest, errInfo, errThresholds, errNetwork} {
		if err != nil {
			t.Fatal(err)
		}
	}
	version, err := jellyfin.ParseVersion(public.Version)
	if err != nil || !version.AtLeast(10, 10) || public.ID != info.ID || tested.ID != info.ID {
		t.Errorf("%v %+v %+v %+v", err, public, tested, info)
	}
	if thresholds.MaxResumePct <= thresholds.MinResumePct || thresholds.MinResumeDurationSeconds <= 0 {
		t.Errorf("thresholds %+v", thresholds)
	}
}

func checkUsersAndLibraries(ctx context.Context, t *testing.T, c *jellyfin.Client) {
	t.Helper()
	all, errUsers := c.Users(ctx)
	libraries, errLibraries := c.Libraries(ctx)
	if errUsers != nil || errLibraries != nil {
		t.Fatal(errUsers, errLibraries)
	}
	admins := 0
	for _, u := range all {
		if u.Policy.IsAdministrator {
			admins++
		}
	}
	if len(all) != len(users) || admins != 1 {
		t.Errorf("users %+v", all)
	}
	kinds := []string{}
	for _, l := range libraries {
		kinds = append(kinds, l.CollectionType)
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"movies", "music", "tvshows"}) {
		t.Errorf("libraries %+v", libraries)
	}
}

func checkCatalogue(ctx context.Context, t *testing.T, c *jellyfin.Client) {
	t.Helper()
	all, errAll := c.Items(ctx, jellyfin.ItemsQuery{Limit: 200})
	newest, errNewest := c.Items(ctx, jellyfin.ItemsQuery{Limit: 200, NewestCreated: true})
	none, errSince := c.Items(ctx, jellyfin.ItemsQuery{Limit: 200, SavedSince: time.Now().Add(24 * time.Hour)})
	if errAll != nil || errNewest != nil || errSince != nil {
		t.Fatal(errAll, errNewest, errSince)
	}
	checkPages(ctx, t, c, all)
	checkSavedSince(t, len(none), len(all))
	if len(newest) != len(all) {
		t.Errorf("newest %d of %d", len(newest), len(all))
	}
	checkEpisode(ctx, t, c, all)
}

func checkSavedSince(t *testing.T, found, all int) {
	t.Helper()
	want := 0
	if !filtersBySaveDate() {
		want = all
	}
	if found != want {
		t.Errorf("saved in the future %d of %d, want %d", found, all, want)
	}
}

func checkEpisode(ctx context.Context, t *testing.T, c *jellyfin.Client, all []jellyfin.Item) {
	t.Helper()
	i := slices.IndexFunc(all, func(i jellyfin.Item) bool { return i.Name == "Synthetic Show S01E01" })
	if i < 0 || all[i].SeriesID == "" || all[i].SeasonID == "" || all[i].RunTimeTicks == 0 || all[i].Path == "" ||
		len(all[i].MediaSources) != 1 || len(all[i].MediaSources[0].MediaStreams) < 2 || all[i].DateCreated.IsZero() {
		t.Errorf("episode in %+v", all)
	}
	above, err := c.Ancestors(ctx, all[max(i, 0)].ID)
	if err != nil || len(above) < 2 {
		t.Errorf("ancestors %+v %v", above, err)
	}
}

// checkPages walks the catalogue two at a time and must meet every item once.
func checkPages(ctx context.Context, t *testing.T, c *jellyfin.Client, all []jellyfin.Item) {
	t.Helper()
	var walked []string
	for start := 0; start <= len(all)+2; start += 2 {
		page, err := c.Items(ctx, jellyfin.ItemsQuery{Start: start, Limit: 2, NewestCreated: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, one := range page {
			walked = append(walked, one.ID)
		}
	}
	want := make([]string, len(all))
	for i, one := range all {
		want[i] = one.ID
	}
	slices.Sort(walked)
	slices.Sort(want)
	if !slices.Equal(walked, want) {
		t.Errorf("pages gave %d items, one request %d", len(walked), len(want))
	}
}

func checkImage(ctx context.Context, t *testing.T, c *jellyfin.Client, id string) {
	t.Helper()
	first, err := c.Image(ctx, id, "Primary", "", 100, "")
	if err != nil || len(first.Body) == 0 || !strings.HasPrefix(first.ContentType, "image/") {
		t.Fatalf("%v %s %d bytes", err, first.ContentType, len(first.Body))
	}
	again, err := c.Image(ctx, id, "Primary", "", 100, first.LastModified)
	if err != nil || !again.NotModified {
		t.Errorf("revalidation: %v %+v", err, again)
	}
}
