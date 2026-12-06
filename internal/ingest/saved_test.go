package ingest_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/vavallee/tallyfin/internal/ingest"
)

// What a worker resumes from is what the database kept, which is JSON.
func TestSaved_ResumesExactlyWhatWasWritten(t *testing.T) {
	for _, id := range []string{"V1", "V2", "V7", "V9"} {
		for _, file := range recordings(t, id) {
			state, _ := replay(t, file)
			want := ingest.Saved{State: state}

			body, err := json.Marshal(want)
			var got ingest.Saved
			if err == nil {
				err = json.Unmarshal(body, &got)
			}

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %v\n got %+v\nwant %+v", file, err, got.State, want.State)
			}
		}
	}
}
