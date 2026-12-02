package mac_test

import (
	"bytes"
	"testing"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
)

var purposes = []mac.Purpose{mac.Sessions, mac.CSRF, mac.Tokens, mac.Setup, mac.UpstreamState}

func master(fill byte) []byte { return bytes.Repeat([]byte{fill}, 32) }

func ring(t *testing.T, masters ...[]byte) *mac.Ring {
	t.Helper()
	r, err := mac.NewRing(masters...)
	if err != nil {
		t.Fatalf("NewRing: %v", err)
	}
	return r
}

func TestMAC_EachPurposeHasItsOwnKey(t *testing.T) {
	r := ring(t, master(1))
	seen := map[string]mac.Purpose{}

	for _, purpose := range purposes {
		sum := r.Sum(purpose, []byte("message"))
		if len(sum.MAC) != 32 || sum.KeyID == "" {
			t.Fatalf("%s: Sum = %+v", purpose, sum)
		}
		if other, repeated := seen[string(sum.MAC)]; repeated {
			t.Errorf("%s and %s share a key", purpose, other)
		}
		seen[string(sum.MAC)] = purpose
	}
}

func TestMAC_VerifyOnlyTheSamePurposeAndMessage(t *testing.T) {
	r := ring(t, master(1))
	sum := r.Sum(mac.Sessions, []byte("message"))

	if !r.Verify(mac.Sessions, []byte("message"), sum) {
		t.Error("Verify refused its own sum")
	}
	if r.Verify(mac.Tokens, []byte("message"), sum) {
		t.Error("a session MAC verified as a token MAC")
	}
	if r.Verify(mac.Sessions, []byte("other"), sum) {
		t.Error("verified another message")
	}
}

func TestMAC_KeyIDFollowsTheMasterKey(t *testing.T) {
	a := ring(t, master(1)).Sum(mac.Tokens, nil).KeyID
	same := ring(t, master(1)).Sum(mac.Tokens, nil).KeyID
	b := ring(t, master(2)).Sum(mac.Tokens, nil).KeyID

	if a != same || a == b {
		t.Errorf("key ids %q, %q, %q: want stable and distinct per master", a, same, b)
	}
}

func TestMAC_VerifiesWithARetiredKey(t *testing.T) {
	old := ring(t, master(1)).Sum(mac.Tokens, []byte("m"))
	rotated := ring(t, master(2), master(1))

	if !rotated.Verify(mac.Tokens, []byte("m"), old) {
		t.Error("retired key not accepted")
	}
	if rotated.Sum(mac.Tokens, []byte("m")).KeyID == old.KeyID {
		t.Error("new sums still use the retired key")
	}
	if ring(t, master(2)).Verify(mac.Tokens, []byte("m"), old) {
		t.Error("a removed key was accepted")
	}
}

func TestMAC_RefusesShortOrMissingMasters(t *testing.T) {
	for name, masters := range map[string][][]byte{"none": nil, "short": {make([]byte, 31)}} {
		if _, err := mac.NewRing(masters...); err == nil {
			t.Errorf("%s: NewRing succeeded", name)
		}
	}
}
