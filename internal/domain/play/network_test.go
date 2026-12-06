package play_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

func TestNetwork_ClassifiesAgainstServerSubnets(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "jellyfin", "testdata", "jellyfin", "*", "v4", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no V4 recordings: %v", err)
	}
	for _, file := range files {
		body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
		if err != nil {
			t.Fatal(err)
		}
		var recorded struct{ LocalNetworkSubnets []string }
		if err := json.Unmarshal(body, &recorded); err != nil || len(recorded.LocalNetworkSubnets) == 0 {
			t.Fatalf("%s: %v", file, err)
		}
		for address, want := range map[string]play.Network{
			"192.0.2.7": play.LAN, "::ffff:192.0.2.7": play.LAN, "2001:db8::9": play.LAN, "127.0.0.1": play.LAN,
			"192.0.2.7:51000": play.LAN, "10.0.0.1": play.WAN, "203.0.113.9": play.WAN,
			"": play.UnknownNetwork, "a proxy": play.UnknownNetwork,
		} {
			if got := play.Classify(address, recorded.LocalNetworkSubnets); got != want {
				t.Errorf("%s: %q is %q, want %q", file, address, got, want)
			}
		}
	}
}

// Jellyfin takes bare addresses, and "!" for a subnet that is not local.
func TestNetwork_ExclusionsAndBareAddresses(t *testing.T) {
	subnets := []string{"10.0.0.0/8", "!10.9.0.0/16", "203.0.113.5"}
	for address, want := range map[string]play.Network{"10.1.1.1": play.LAN, "10.9.1.1": play.WAN, "203.0.113.5": play.LAN} {
		if got := play.Classify(address, subnets); got != want {
			t.Errorf("%q is %q, want %q", address, got, want)
		}
	}
}

// The ranges Jellyfin 10.11 falls back to when it has no subnets of its own.
func TestNetwork_FallsBackToRFC1918(t *testing.T) {
	for _, subnets := range [][]string{nil, {"nonsense"}, {"!10.9.0.0/16"}} {
		for address, want := range map[string]play.Network{
			"10.1.1.1": play.LAN, "172.31.0.1": play.LAN, "192.168.1.1": play.LAN, "127.0.0.1": play.LAN,
			"::1": play.LAN, "fd00::1": play.LAN, "fec0::1": play.LAN,
			"172.32.0.1": play.WAN, "100.64.0.1": play.WAN, "198.51.100.1": play.WAN,
		} {
			if got := play.Classify(address, subnets); got != want {
				t.Errorf("%v: %q is %q, want %q", subnets, address, got, want)
			}
		}
	}
}

// from is a session of its own user at address.
func from(n int, address string) play.Session {
	out := watching(movie("a"), 0, 0)
	id := strconv.Itoa(n)
	out.ID, out.UserID, out.DeviceID, out.RemoteAddress = "session-"+id, "user-"+id, "device-"+id, address
	return out
}

func networks(tl *timeline) (out []play.Network) {
	for _, p := range tl.state.Open {
		out = append(out, p.Network)
	}
	return out
}

func TestNetwork_ManyUsersOnePrivateAddressIsUnknown(t *testing.T) {
	tl := newTimeline(t)
	proxy := "192.168.1.2"
	tl.pushed(0, from(1, proxy), from(2, proxy))
	if got := networks(tl); !slices.Equal(got, []play.Network{play.LAN, play.LAN}) || len(tl.state.SharedAddresses) != 0 {
		t.Fatalf("two users: %v %v", got, tl.state.SharedAddresses)
	}

	tl.pushed(s, from(1, proxy), from(2, proxy), from(3, proxy))

	unknown := []play.Network{play.UnknownNetwork, play.UnknownNetwork, play.UnknownNetwork}
	if got := networks(tl); !slices.Equal(got, unknown) || !slices.Equal(tl.state.SharedAddresses, []string{proxy}) {
		t.Errorf("three users: %v %v", got, tl.state.SharedAddresses)
	}
	tl.pushed(2*s, from(1, proxy))
	if got := networks(tl); !slices.Equal(got, unknown[:1]) || len(tl.state.SharedAddresses) != 0 {
		t.Errorf("an address shown to be shared stays unknown: %v %v", got, tl.state.SharedAddresses)
	}
}

func TestNetwork_ManyUsersOnePublicAddressIsARemoteHousehold(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, from(1, "203.0.113.4"), from(2, "203.0.113.4"), from(3, "203.0.113.4"))

	if got := networks(tl); !slices.Equal(got, []play.Network{play.WAN, play.WAN, play.WAN}) {
		t.Errorf("%v", got)
	}
}

func TestNetwork_ThePlayFollowsTheViewer(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, from(1, "192.168.1.9"))

	tl.pushed(s, from(1, "203.0.113.4"))

	if got := tl.state.Open[0]; got.Network != play.WAN || got.RemoteAddress != "203.0.113.4" {
		t.Errorf("%s %s", got.Network, got.RemoteAddress)
	}
}

func TestL16_HeaderCountsAndEstimatedBandwidth(t *testing.T) {
	rate := func(n int64) *int64 { return &n }
	open := func(method string, network play.Network, bitrate *int64) play.Instance {
		return play.Instance{Network: network, Segment: play.Segment{Projection: play.Projection{PlayMethod: method}}, Now: play.Gauges{Bitrate: bitrate}}
	}

	got := play.Summarise([]play.Instance{
		open("DirectPlay", play.LAN, rate(10)),
		open("DirectStream", play.WAN, rate(20)),
		open("Transcode", play.WAN, rate(30)),
		open("Transcode", play.UnknownNetwork, rate(40)),
		open("", play.LAN, nil),
	})

	if got.Streams != 5 || got.DirectPlay != 1 || got.DirectStream != 1 || got.Transcode != 2 || got.WithoutBitrate != 1 ||
		*got.Bandwidth != 100 || *got.LANBandwidth != 10 || *got.WANBandwidth != 50 {
		t.Errorf("%+v", got)
	}
	if none := play.Summarise([]play.Instance{open("DirectPlay", play.LAN, nil)}); none.Bandwidth != nil || none.LANBandwidth != nil {
		t.Errorf("%+v", none)
	}
}
