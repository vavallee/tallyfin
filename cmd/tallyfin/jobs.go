package main

import (
	"context"
	"time"

	"github.com/vavallee/tallyfin/internal/config"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/retention"
	"github.com/vavallee/tallyfin/internal/store"
)

// retentionKind removes what has aged out, once a day.
func retentionKind(cfg config.Config, target retention.Store, report func(map[string]int64)) jobs.Kind {
	policy := retention.Policy{
		AddressDays: cfg.AddressRetentionDays, StoreAddresses: cfg.StoreAddresses,
		RawPayloadDays: cfg.RawRetentionDays, AuditDays: cfg.AuditRetentionDays, HistoryDays: cfg.HistoryRetentionDays,
	}
	return jobs.Kind{
		Name: "retention", Every: 24 * time.Hour, Timeout: 10 * time.Minute,
		MaxAttempts: 3, Backoff: 5 * time.Minute, Concurrency: 1,
		Run: func(ctx context.Context, _ []byte) error {
			changed, err := retention.Run(ctx, target, policy, time.Now())
			report(changed)
			return err
		},
	}
}

func (s *service) startJobs(ctx context.Context) error {
	runner, err := jobs.New(jobs.Config{
		Store: store.NewJobs(s.pool), Logger: s.log,
		Kinds: []jobs.Kind{retentionKind(s.cfg, store.NewRetention(s.pool), func(changed map[string]int64) {
			s.log.Info("retention applied", "changed", changed)
		})},
	})
	if err != nil {
		return err
	}
	s.jobs = runner
	return runner.Start(ctx)
}

func (s *service) stopJobs(ctx context.Context) error { return s.jobs.Stop(ctx) }
