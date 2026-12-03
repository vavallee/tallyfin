package jellyfin_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// subscribe opens a subscription and consumes the first snapshot.
func subscribe(t *testing.T, policy string, tune func(*jellyfin.Client)) (*jellyfin.Subscription, *fake.Fake) {
	t.Helper()
	c, f, _ := setup(t, fake.Options{State: full()}, policy)
	if tune != nil {
		tune(c)
	}
	s, err := c.Subscribe(within(t), 1500*time.Millisecond)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, f
}

func next(t *testing.T, s *jellyfin.Subscription) jellyfin.Event {
	t.Helper()
	e, err := s.Next(within(t))
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return e
}

func TestSubscribe_DeliversSessionSnapshots(t *testing.T) {
	s, f := subscribe(t, "", nil)

	first := next(t, s)
	if err := f.Set(t.Context(), fake.State{Sessions: []fake.Session{}}); err != nil {
		t.Fatal(err)
	}
	second := next(t, s)

	if first.Type != jellyfin.MessageSessions || len(first.Sessions) != 1 || len(first.Sessions[0].Raw) == 0 ||
		second.Type != jellyfin.MessageSessions || second.Sessions == nil || len(second.Sessions) != 0 {
		t.Errorf("first %+v\nsecond %+v", first, second)
	}
	if got := f.Received(); len(got) == 0 || got[0] != `{"MessageType":"SessionsStart","Data":"0,1500"}` {
		t.Errorf("received %v", got)
	}
}

func TestSubscribe_SaysItIsAliveAndHidesTheAnswers(t *testing.T) {
	s, f := subscribe(t, "", func(c *jellyfin.Client) { c.KeepAlive, c.Silence = 20*time.Millisecond, 5*time.Second })
	next(t, s)

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	event, err := s.Next(ctx)

	alive := slices.IndexFunc(f.Received(), func(m string) bool { return m == `{"MessageType":"KeepAlive"}` })
	if err == nil || event.Type != "" || alive < 0 {
		t.Errorf("event %+v, %v, received %v", event, err, f.Received())
	}
}

func TestSubscribe_SilenceEndsIt(t *testing.T) {
	s, f := subscribe(t, "", func(c *jellyfin.Client) { c.KeepAlive, c.Silence = 20*time.Millisecond, 200*time.Millisecond })
	next(t, s)
	f.Inject(fake.Fault{Kind: fake.Silence})

	ctx := within(t)
	var err error
	for err == nil {
		_, err = s.Next(ctx)
	}

	expect(t, "silence", err, upstream.Unavailable)
	if ctx.Err() != nil {
		t.Error("only the caller's deadline ended it")
	}
}

func TestSubscribe_FailuresEndItWithATypedError(t *testing.T) {
	cases := map[string]struct {
		send string
		want upstream.Outcome
	}{
		"dropped":           {"", upstream.Unavailable},
		"not JSON":          {"{", upstream.Invalid},
		"sessions not list": {`{"MessageType":"Sessions","Data":null}`, upstream.Invalid},
		"too large":         {`{"MessageType":"Sessions","Data":"` + strings.Repeat("a", 70_000) + `"}`, upstream.TooLarge},
	}
	for name, tc := range cases {
		s, f := subscribe(t, `"message_cap":65536`, nil)
		next(t, s)
		if tc.send == "" {
			f.Inject(fake.Fault{Kind: fake.Drop, Route: "GET /socket"})
		} else if err := f.Send(t.Context(), []byte(tc.send)); err != nil {
			t.Fatal(err)
		}
		_, err := s.Next(within(t))
		expect(t, name, err, tc.want)
	}
}

func TestSubscribe_PassesOtherMessagesOn(t *testing.T) {
	s, f := subscribe(t, "", nil)
	next(t, s)

	message := `{"MessageType":"ServerRestarting","MessageId":"` + fixture.ID(9) + `"}`
	later := `{"MessageType":"SomethingNew","Data":{"n":1}}`
	if err := f.Send(t.Context(), []byte(message)); err != nil {
		t.Fatal(err)
	}
	if err := f.Send(t.Context(), []byte(later)); err != nil {
		t.Fatal(err)
	}

	first, second := next(t, s), next(t, s)
	if first.Type != jellyfin.MessageServerRestarting || second.Type != "SomethingNew" || string(second.Data) != `{"n":1}` {
		t.Errorf("%+v %+v", first, second)
	}
}
