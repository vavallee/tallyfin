package store_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

func TestAudit_AppendAndPageNewestFirst(t *testing.T) {
	ctx := t.Context()
	pool := testdb.New(t)
	events := store.NewAudit(pool)
	full := audit.Event{
		Occurred: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), AccountID: 1, TokenID: 2, Method: "token",
		Address: netip.MustParseAddr("2001:db8::1"), Action: "a", Target: "t", Outcome: "success", RequestID: "r",
	}
	empty := audit.Event{Occurred: full.Occurred, Action: "b", Outcome: "failure"}
	for _, e := range []audit.Event{full, empty, empty} {
		if err := events.AppendEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	first, firstErr := events.Events(ctx, 0, 2)
	if firstErr != nil || len(first) != 2 || first[0].ID <= first[1].ID {
		t.Fatalf("first page = %+v, %v", first, firstErr)
	}
	rest, restErr := events.Events(ctx, first[1].ID, 2)

	var nulls int
	err := pool.QueryRow(ctx, `select count(*) from audit_event where account_id is null and token_id is null
		and auth_method is null and address is null and target is null and request_id is null`).Scan(&nulls)
	if restErr != nil || len(rest) != 1 || err != nil || nulls != 2 {
		t.Fatalf("rest %+v %v, nulls %d %v", rest, restErr, nulls, err)
	}
	full.ID, rest[0].Occurred = rest[0].ID, rest[0].Occurred.UTC()
	if rest[0] != full {
		t.Errorf("read back %+v, want %+v", rest[0], full)
	}
}
