package ingest_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

func TestObserve_ReadsWhatTheRulesUse(t *testing.T) {
	checkIn := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

	got := ingest.Observe([]jellyfin.Session{{
		ID: "s", UserID: "u", DeviceID: "d", LastPlaybackCheckIn: checkIn,
		AdditionalUsers: []jellyfin.SessionUser{{UserID: "u2"}},
		NowPlayingItem:  &jellyfin.Item{ID: "i", Type: "Video", ExtraType: "BehindTheScenes", RunTimeTicks: 600_000_000},
		PlayState:       jellyfin.PlayState{PositionTicks: 10_000_000, IsPaused: true},
	}, {ID: "idle"}})

	want := play.Session{
		ID: "s", UserID: "u", DeviceID: "d", CheckIn: checkIn, Position: time.Second, Paused: true,
		AdditionalUserIDs: []string{"u2"},
	}
	item := play.Item{ID: "i", Type: "Video", ExtraType: "BehindTheScenes", Runtime: time.Minute}
	if len(got) != 2 || got[0].Item == nil || *got[0].Item != item || got[1].Item != nil {
		t.Fatalf("%+v", got)
	}
	got[0].Item = nil
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("%+v", got[0])
	}
}

func TestObserve_TicksOutsideADurationAreBounded(t *testing.T) {
	got := ingest.Observe([]jellyfin.Session{{
		NowPlayingItem: &jellyfin.Item{RunTimeTicks: math.MaxInt64},
		PlayState:      jellyfin.PlayState{PositionTicks: -5},
	}})

	if got[0].Position != 0 || got[0].Item.Runtime <= 0 {
		t.Errorf("%+v %+v", got[0], got[0].Item)
	}
}
