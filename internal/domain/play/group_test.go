package play_test

import (
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

// L12.
func TestGrouping_WhetherAPlayResumesThePreviousOne(t *testing.T) {
	grouping := play.Grouping{On: true, ResumeTolerance: time.Minute}
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	// 40 % of a 100-minute film.
	previous := play.Grouped{StartedAt: at, Final: 40 * time.Minute}
	resumed := func(from time.Duration) play.Grouped {
		return play.Grouped{StartedAt: at.Add(time.Hour), Start: from}
	}
	watched := previous
	watched.Watched = true

	for name, c := range map[string]struct {
		grouping       play.Grouping
		previous, next play.Grouped
		want           bool
	}{
		"stopped at 40 %, resumed at 39.5 %": {grouping, previous, resumed(39*time.Minute + 30*time.Second), true},
		"resumed further on":                 {grouping, previous, resumed(50 * time.Minute), true},
		"rewound past the tolerance":         {grouping, previous, resumed(38 * time.Minute), false},
		"the previous play was watched":      {grouping, watched, resumed(40 * time.Minute), false},
		"grouping off":                       {play.Grouping{ResumeTolerance: time.Minute}, previous, resumed(40 * time.Minute), false},
		"the same programme within a day": {grouping, play.Grouped{Live: true, StartedAt: at},
			play.Grouped{Live: true, StartedAt: at.Add(23 * time.Hour)}, true},
		"the same programme a day later": {grouping, play.Grouped{Live: true, StartedAt: at},
			play.Grouped{Live: true, StartedAt: at.Add(25 * time.Hour)}, false},
	} {
		if got := c.grouping.Continues(c.previous, c.next); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
