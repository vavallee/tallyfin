package store_test

import (
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

// What each step changes is tested with the policy in internal/retention; this
// is that every statement runs under the application role.
func TestRetention_EveryStatementRunsAsTheApplication(t *testing.T) {
	ctx := t.Context()
	r := store.NewRetention(testdb.New(t))
	old := time.Now().AddDate(-2, 0, 0)

	for name, step := range map[string]func() (int64, error){
		"truncate":     func() (int64, error) { return r.TruncateAddresses(ctx, old) },
		"forget":       func() (int64, error) { return r.ForgetAddresses(ctx, old) },
		"raw payloads": func() (int64, error) { return r.PurgeRawPayloads(ctx, old) },
		"audit":        func() (int64, error) { return r.PurgeAudit(ctx, old) },
		"plays":        func() (int64, error) { return r.PurgePlays(ctx, old) },
		"connections":  func() (int64, error) { return r.PurgeConnections(ctx, old) },
		"jobs":         func() (int64, error) { return r.PurgeFinishedJobs(ctx, old) },
	} {
		if changed, err := step(); err != nil || changed != 0 {
			t.Errorf("%s: %d, %v", name, changed, err)
		}
	}
	if _, err := r.PurgeAudit(ctx, time.Now()); err == nil {
		t.Error("recent audit events could be purged")
	}
}
