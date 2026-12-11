package stats

import (
	"fmt"
	"strings"
	"time"
)

// Bucket is what plays are counted by (L18).
type Bucket string

// The buckets.
const (
	Day     Bucket = "day"
	Month   Bucket = "month"
	Hour    Bucket = "hour"    // of the day
	Weekday Bucket = "weekday" // of the week
)

// Labels are every bucket there is from the first date to the last, so that
// one without plays is shown as empty. A label is a calendar reading in the
// reader's time zone, as the database writes it, not an instant: only the
// dates of first and last are used.
func Labels(bucket Bucket, first, last time.Time, weekStart time.Weekday) []string {
	var out []string
	switch bucket {
	case Hour:
		for h := range 24 {
			out = append(out, fmt.Sprintf("%02d", h))
		}
	case Weekday:
		for d := range 7 {
			out = append(out, strings.ToLower(time.Weekday((int(weekStart)+d)%7).String()))
		}
	case Month:
		end := last.Format("2006-01")
		for m := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC); m.Format("2006-01") <= end; m = m.AddDate(0, 1, 0) {
			out = append(out, m.Format("2006-01"))
		}
	default:
		end := last.Format(time.DateOnly)
		y, mo, d := first.Date()
		for day := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC); day.Format(time.DateOnly) <= end; day = day.AddDate(0, 0, 1) {
			out = append(out, day.Format(time.DateOnly))
		}
	}
	return out
}

// DayStarts are the midnights from one up to, not including, another, in the
// time zone they are in.
func DayStarts(from, until time.Time) []time.Time {
	var out []time.Time
	y, m, d := from.Date()
	for i := 0; ; i++ {
		start := time.Date(y, m, d+i, 0, 0, 0, 0, from.Location())
		if !start.Before(until) {
			return out
		}
		out = append(out, start)
	}
}

// Resolution is the class of a picture's size, by either side so that a wide
// or a narrow picture is not put a class lower; empty when the size is unknown.
func Resolution(width, height int) string {
	switch {
	case width <= 0 && height <= 0:
		return ""
	case width >= 3200 || height >= 1800:
		return "4k"
	case width >= 2400 || height >= 1300:
		return "1440p"
	case width >= 1800 || height >= 1000:
		return "1080p"
	case width >= 1200 || height >= 700:
		return "720p"
	}
	return "sd"
}
