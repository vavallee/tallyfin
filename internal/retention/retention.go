// Package retention removes what is older than the configured limits
// (docs/THREAT_MODEL.md section 8).
package retention

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The youngest an audit row may be when removed or stripped of its address.
// The database enforces its own floors, a day lower, against the application.
const (
	MinAuditDays   = 30
	MinAddressDays = 7
	finishedJobs   = 30 * 24 * time.Hour
)

// Policy says how long things are kept.
type Policy struct {
	AddressDays    int  // after which a client address is truncated
	StoreAddresses bool // false keeps no address at all
	RawPayloadDays int
	AuditDays      int
	HistoryDays    int // zero keeps history forever
}

// Store removes and truncates. Each method returns how many rows it changed.
type Store interface {
	// TruncateAddresses cuts addresses older than cutoff to /24 or /48.
	TruncateAddresses(ctx context.Context, cutoff time.Time) (int64, error)
	// ForgetAddresses removes every address, and those of audit rows older
	// than auditCutoff.
	ForgetAddresses(ctx context.Context, auditCutoff time.Time) (int64, error)
	PurgeRawPayloads(ctx context.Context, cutoff time.Time) (int64, error)
	PurgeAudit(ctx context.Context, cutoff time.Time) (int64, error)
	PurgePlays(ctx context.Context, cutoff time.Time) (int64, error)
	// PurgeConnections removes the history of servers' connections.
	PurgeConnections(ctx context.Context, cutoff time.Time) (int64, error)
	PurgeFinishedJobs(ctx context.Context, cutoff time.Time) (int64, error)
}

const day = 24 * time.Hour

type step struct {
	name string
	run  func(context.Context, time.Time) (int64, error)
	age  time.Duration
}

// Run applies the policy as of now and returns what it changed, by name. A
// step that fails does not stop the others.
func Run(ctx context.Context, store Store, policy Policy, now time.Time) (map[string]int64, error) {
	changed := map[string]int64{}
	var failed []error
	for _, s := range steps(store, policy) {
		n, err := s.run(ctx, now.Add(-s.age))
		changed[s.name] = n
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", s.name, err))
		}
	}
	return changed, errors.Join(failed...)
}

func steps(store Store, p Policy) []step {
	days := func(n int) time.Duration { return time.Duration(n) * day }
	addresses := step{"addresses_truncated", store.TruncateAddresses, days(p.AddressDays)}
	if !p.StoreAddresses {
		addresses = step{"addresses_forgotten", store.ForgetAddresses, days(MinAddressDays)}
	}
	all := []step{
		addresses,
		{"raw_payloads_purged", store.PurgeRawPayloads, days(p.RawPayloadDays)},
		{"audit_events_purged", store.PurgeAudit, days(p.AuditDays)},
		{"connections_purged", store.PurgeConnections, days(p.AuditDays)},
		{"jobs_purged", store.PurgeFinishedJobs, finishedJobs},
	}
	if p.HistoryDays > 0 {
		all = append(all, step{"plays_purged", store.PurgePlays, days(p.HistoryDays)})
	}
	return all
}
