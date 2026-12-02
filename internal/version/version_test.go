package version

import "testing"

func TestInfoString(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{name: "release with commit", info: Info{Version: "1.2.3", Commit: "abc1234"}, want: "tallyfin 1.2.3 (abc1234)"},
		{name: "release without commit", info: Info{Version: "1.2.3"}, want: "tallyfin 1.2.3"},
		{name: "unset version reads as a development build", info: Info{}, want: "tallyfin dev"},
		{name: "development build with commit", info: Info{Commit: "abc1234"}, want: "tallyfin dev (abc1234)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCurrentReportsLinkerValues(t *testing.T) {
	version, commit = "9.9.9", "fedcba9"
	t.Cleanup(func() { version, commit = "", "" })

	want := Info{Version: "9.9.9", Commit: "fedcba9"}
	if got := Current(); got != want {
		t.Errorf("Current() = %+v, want %+v", got, want)
	}
}
