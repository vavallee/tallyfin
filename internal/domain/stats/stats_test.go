package stats_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/stats"
)

func at(clock string) time.Time {
	t, err := time.Parse(time.RFC3339, "2026-01-01T"+clock+":00Z")
	if err != nil {
		panic(err)
	}
	return t
}

// L16: concurrent at t are those with start <= t < end, overall and per
// decision.
func TestMeter_MostConcurrentOverallAndPerDecision(t *testing.T) {
	meter := stats.NewMeter(at("00:00"), []time.Time{at("00:00")})
	for _, i := range []stats.Interval{
		{Start: at("10:00"), End: at("11:00"), Class: "direct_play"},
		{Start: at("10:10"), End: at("10:30"), Class: "transcode"},
		{Start: at("10:20"), End: at("10:50"), Class: "transcode"},
		{Start: at("10:30"), End: at("10:40"), Class: "direct_play"}, // as one ends
		{Start: at("11:00"), End: at("12:00"), Class: "direct_play"},
	} {
		meter.Add(i)
	}

	got := meter.Result()

	if got.Peak != (stats.Peak{Count: 3, At: at("10:20")}) ||
		got.Classes["direct_play"] != (stats.Peak{Count: 2, At: at("10:30")}) ||
		got.Classes["transcode"] != (stats.Peak{Count: 2, At: at("10:20")}) {
		t.Errorf("%+v", got)
	}
}

// A stream running into a bucket, or into the range, counts there.
func TestMeter_MaximumOfEachBucket(t *testing.T) {
	from := at("10:00")
	meter := stats.NewMeter(from, []time.Time{from, at("11:00"), at("12:00"), at("13:00")})
	meter.Add(stats.Interval{Start: at("09:00"), End: at("11:30"), Class: "copy"}) // began before the range
	meter.Add(stats.Interval{Start: at("09:30"), End: at("10:00"), Class: "copy"}) // ended before it
	meter.Add(stats.Interval{Start: at("11:10"), End: at("11:20"), Class: "copy"})
	meter.Add(stats.Interval{Start: at("11:40"), End: at("11:40"), Class: "copy"}) // no length

	got := meter.Result()

	all := []int{}
	for _, bucket := range got.Buckets {
		all = append(all, bucket.All)
	}
	if !slices.Equal(all, []int{1, 2, 0, 0}) || got.Buckets[1].Classes["copy"] != 2 || got.Peak.At != at("11:10") {
		t.Errorf("%v %+v", all, got)
	}
}

func TestLabels_AreGapFree(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, c := range []struct {
		bucket            stats.Bucket
		first, last, want string
		weekStart         time.Weekday
	}{
		{stats.Day, "2026-02-27", "2026-03-02", "2026-02-27 2026-02-28 2026-03-01 2026-03-02", time.Monday},
		{stats.Day, "2026-03-02", "2026-03-01", "", time.Monday},
		{stats.Month, "2025-11-30", "2026-02-01", "2025-11 2025-12 2026-01 2026-02", time.Monday},
		{stats.Weekday, "2026-01-01", "2026-01-01", "sunday monday tuesday wednesday thursday friday saturday", time.Sunday},
		{stats.Weekday, "2026-01-01", "2026-01-01", "monday tuesday wednesday thursday friday saturday sunday", time.Monday},
	} {
		got := strings.Join(stats.Labels(c.bucket, day(c.first), day(c.last), c.weekStart), " ")
		if got != c.want {
			t.Errorf("%s %s to %s: %q", c.bucket, c.first, c.last, got)
		}
	}
	hours := stats.Labels(stats.Hour, day("2026-01-01"), day("2026-01-01"), time.Monday)
	if len(hours) != 24 || hours[0] != "00" || hours[23] != "23" {
		t.Errorf("%v", hours)
	}
}

// Day boundaries are local midnights, so a day can be 23 or 25 hours long.
func TestDayStarts_FollowTheClockOfTheZone(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}

	got := stats.DayStarts(time.Date(2026, 3, 28, 0, 0, 0, 0, london), time.Date(2026, 3, 31, 0, 0, 0, 0, london))

	if len(got) != 3 || got[1].Sub(got[0]) != 24*time.Hour || got[2].Sub(got[1]) != 23*time.Hour {
		t.Errorf("%v", got)
	}
}

func TestResolution(t *testing.T) {
	for _, c := range []struct {
		width, height int
		want          string
	}{
		{3840, 2160, "4k"}, {3840, 1600, "4k"}, {2560, 1440, "1440p"}, {1920, 1080, "1080p"}, {1920, 800, "1080p"},
		{1440, 1080, "1080p"}, {1280, 720, "720p"}, {720, 576, "sd"}, {0, 0, ""},
	} {
		if got := stats.Resolution(c.width, c.height); got != c.want {
			t.Errorf("%dx%d: %q", c.width, c.height, got)
		}
	}
}
