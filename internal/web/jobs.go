package web

import (
	"net/http"
	"time"

	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/jobs"
)

type scheduleResponse struct {
	Kind       string     `json:"kind"`
	LastRun    *time.Time `json:"lastRun,omitempty"`
	NextRun    time.Time  `json:"nextRun"`
	LastStatus string     `json:"lastStatus,omitempty"`
	LastError  string     `json:"lastError,omitempty"` // redacted when stored
}

func (d Deps) listJobs(w http.ResponseWriter, r *http.Request) error {
	var schedules []jobs.ScheduleStatus
	if d.Schedules != nil {
		found, err := d.Schedules(r.Context())
		if err != nil {
			return err
		}
		schedules = found
	}
	items := make([]scheduleResponse, len(schedules))
	for i, s := range schedules {
		items[i] = scheduleResponse(s)
		items[i].NextRun = s.NextRun.UTC()
		if s.LastRun != nil {
			ran := s.LastRun.UTC()
			items[i].LastRun = &ran
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, ""))
}
