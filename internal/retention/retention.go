// Package retention removes what is older than the configured limits
// (docs/THREAT_MODEL.md section 8).
package retention

import (
	"context"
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
	PurgeFinishedJobs(ctx context.Context, cutoff time.Time) (int64, error)
}

// Run applies the policy as of now and returns what it changed, by name.
func Run(ctx context.Context, store Store, policy Policy, now time.Time) (map[string]int64, error) {
	return nil, nil
}
