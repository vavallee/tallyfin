package main

import (
	"context"
	"time"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/config"
	"github.com/vavallee/tallyfin/internal/images"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/retention"
	"github.com/vavallee/tallyfin/internal/serversync"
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

// purgeKind trims the picture cache once a day.
func purgeKind(cache *images.Service, report func(removed int)) jobs.Kind {
	return jobs.Kind{
		Name: "image.purge", Every: 24 * time.Hour, Timeout: 10 * time.Minute,
		MaxAttempts: 3, Backoff: 5 * time.Minute, Concurrency: 1,
		Run: func(ctx context.Context, _ []byte) error {
			removed, err := cache.Purge(ctx)
			report(removed)
			return err
		},
	}
}

// syncKind reads users and libraries again on a schedule and on request.
func syncKind(cfg config.Config, service *serversync.Service) jobs.Kind {
	return jobs.Kind{
		Name: serversync.Kind, Every: time.Duration(cfg.SyncIntervalHours) * time.Hour,
		Timeout: 10 * time.Minute, MaxAttempts: 3, Backoff: 5 * time.Minute, Concurrency: 1,
		Run: service.Run,
	}
}

// catalogueKinds read the items of the libraries: hourly what changed, weekly
// everything, and every few minutes what was added.
func catalogueKinds(service *catalogue.Service) []jobs.Kind {
	kind := func(name string, every, timeout time.Duration, run func(context.Context, []byte) error) jobs.Kind {
		return jobs.Kind{
			Name: name, Every: every, Timeout: timeout,
			MaxAttempts: 3, Backoff: 5 * time.Minute, Concurrency: 1, Run: run,
		}
	}
	return []jobs.Kind{
		kind(catalogue.Kind, time.Hour, time.Hour, service.Run),
		kind(catalogue.KindRecent, 5*time.Minute, 4*time.Minute, service.RunRecent),
	}
}

const regroupJob = "history.regroup"

// regroupKind works out the groups of the history again, when asked.
func (s *service) regroupKind() jobs.Kind {
	history := store.NewHistory(s.pool)
	return jobs.Kind{
		Name: regroupJob, Timeout: time.Hour, MaxAttempts: 3, Backoff: 5 * time.Minute, Concurrency: 1,
		Run: func(ctx context.Context, _ []byte) error {
			moved, err := history.Regroup(ctx, s.grouping(ctx))
			s.log.Info("history regrouped", "moved", moved)
			return err
		},
	}
}

func (s *service) startJobs(ctx context.Context) error {
	runner, err := jobs.New(jobs.Config{
		Store: store.NewJobs(s.pool), Logger: s.log,
		Kinds: append(catalogueKinds(s.catalogue), s.regroupKind(), retentionKind(s.cfg, store.NewRetention(s.pool), func(changed map[string]int64) {
			s.log.Info("retention applied", "changed", changed)
		}), syncKind(s.cfg, s.sync), purgeKind(s.images, func(removed int) {
			s.log.Info("picture cache purged", "removed", removed)
		})),
	})
	if err != nil {
		return err
	}
	s.jobs = runner
	// Read again at every start (S 3.13); the schedule uses the same key, so
	// a first start does not queue it twice.
	if _, err := runner.Enqueue(ctx, serversync.Kind, serversync.Kind, nil); err != nil {
		return err
	}
	return runner.Start(ctx)
}

func (s *service) stopJobs(ctx context.Context) error { return s.jobs.Stop(ctx) }
