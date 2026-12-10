package play

import "time"

// Grouping is how resumed plays are joined into one history row (L12).
type Grouping struct {
	On              bool
	ResumeTolerance time.Duration
}

// liveWindow is how long after a play of a live programme another still joins
// it.
const liveWindow = 24 * time.Hour

// Grouped is what grouping asks of a counted play.
type Grouped struct {
	Live      bool
	Watched   bool
	Start     time.Duration // position it started at
	Final     time.Duration // position it ended at
	StartedAt time.Time
}

// Continues reports whether next belongs to the group of previous, which is the
// same user's last counted play of the same item, or of the same live
// programme.
func (g Grouping) Continues(previous, next Grouped) bool {
	switch {
	case !g.On:
		return false
	case next.Live:
		return next.StartedAt.Sub(previous.StartedAt) <= liveWindow
	}
	return !previous.Watched && next.Start >= previous.Final-g.ResumeTolerance
}
