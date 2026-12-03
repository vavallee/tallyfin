package web_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jobs"
)

const jobsPath = "/api/v1/system/jobs"

func TestJobsList_ShowsSchedules(t *testing.T) {
	ran := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := deps()
	d.Schedules = func(context.Context) ([]jobs.ScheduleStatus, error) {
		return []jobs.ScheduleStatus{
			{Kind: "retention", LastRun: &ran, NextRun: ran.Add(24 * time.Hour), LastStatus: jobs.Failed, LastError: "disk full"},
			{Kind: "new", NextRun: ran},
		}, nil
	}
	w := newWorld(t, d)

	got := w.request(request{path: jobsPath, cookies: w.signedIn("viewer")})

	expect(t, "list", got, http.StatusOK, `{"items":[{"kind":"retention","lastRun":"2026-01-01T00:00:00Z",`+
		`"nextRun":"2026-01-02T00:00:00Z","lastStatus":"failed","lastError":"disk full"},`+
		`{"kind":"new","nextRun":"2026-01-01T00:00:00Z"}]}`)
	for who, want := range map[string]int{"anonymous": 401, "user": 403, "token settings:read": 200, "token audit:read": 403} {
		if got := w.as(who, http.MethodGet, jobsPath); got.Code != want {
			t.Errorf("%s = %d, want %d", who, got.Code, want)
		}
	}
}
