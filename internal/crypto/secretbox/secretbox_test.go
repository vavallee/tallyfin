package secretbox_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
)

func key(id string, fill byte) secretbox.Key {
	return secretbox.Key{ID: id, Material: bytes.Repeat([]byte{fill}, 32)}
}

func ring(t *testing.T, keys ...secretbox.Key) *secretbox.Ring {
	t.Helper()
	r, err := secretbox.NewRing(keys...)
	if err != nil {
		t.Fatalf("NewRing: %v", err)
	}
	return r
}

func seal(t *testing.T, r *secretbox.Ring, plaintext string, b secretbox.Binding) secretbox.Sealed {
	t.Helper()
	sealed, err := r.Seal([]byte(plaintext), b)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	return sealed
}

var jellyfin1 = secretbox.Binding{Type: "jellyfin_api_key", OwnerID: 1}

func TestSecretbox_RoundTrip(t *testing.T) {
	r := ring(t, key("k1", 1))

	sealed := seal(t, r, "the-api-key", jellyfin1)
	again := seal(t, r, "the-api-key", jellyfin1)
	plain, err := r.Open(sealed, jellyfin1)

	if err != nil || string(plain) != "the-api-key" || sealed.KeyID != "k1" {
		t.Errorf("Open = %q, %v (key %s)", plain, err, sealed.KeyID)
	}
	if bytes.Contains(sealed.Ciphertext, []byte("the-api-key")) {
		t.Error("ciphertext contains the plaintext")
	}
	if bytes.Equal(sealed.Ciphertext, again.Ciphertext) {
		t.Error("sealing twice gave the same ciphertext: the nonce repeats")
	}
}

func TestSecretbox_CiphertextBoundToOwnerAndType(t *testing.T) {
	r := ring(t, key("k1", 1))
	sealed := seal(t, r, "the-api-key", jellyfin1)

	for name, other := range map[string]secretbox.Binding{
		"another upstream": {Type: jellyfin1.Type, OwnerID: 2},
		"another type":     {Type: "smtp_password", OwnerID: 1},
	} {
		if _, err := r.Open(sealed, other); !errors.Is(err, secretbox.ErrDecrypt) {
			t.Errorf("%s: err = %v, want ErrDecrypt", name, err)
		}
	}
}

func TestSecretbox_KeyIDIsAuthenticated(t *testing.T) {
	// Two ids over the same material: only the id differs.
	r := ring(t, key("k1", 1), key("k2", 1))
	sealed := seal(t, r, "x", jellyfin1)
	sealed.KeyID = "k2"

	if _, err := r.Open(sealed, jellyfin1); !errors.Is(err, secretbox.ErrDecrypt) {
		t.Errorf("err = %v, want ErrDecrypt", err)
	}
}

func TestSecretbox_TamperedCiphertextFails(t *testing.T) {
	r := ring(t, key("k1", 1))
	sealed := seal(t, r, "x", jellyfin1)
	sealed.Ciphertext[len(sealed.Ciphertext)-1] ^= 1

	if _, err := r.Open(sealed, jellyfin1); !errors.Is(err, secretbox.ErrDecrypt) {
		t.Errorf("err = %v, want ErrDecrypt", err)
	}
}

func TestSecretbox_DecryptsWithRetiredKeyIDAfterRotation(t *testing.T) {
	old := seal(t, ring(t, key("k1", 1)), "the-api-key", jellyfin1)
	rotated := ring(t, key("k2", 2), key("k1", 1))

	plain, err := rotated.Open(old, jellyfin1)

	if err != nil || string(plain) != "the-api-key" {
		t.Errorf("Open with the retired key = %q, %v", plain, err)
	}
	if got := seal(t, rotated, "y", jellyfin1).KeyID; got != "k2" || rotated.ActiveID() != "k2" {
		t.Errorf("new values are sealed under %s, want k2", got)
	}
}

func TestSecretbox_UnknownKeyID(t *testing.T) {
	sealed := seal(t, ring(t, key("k1", 1)), "x", jellyfin1)

	_, err := ring(t, key("k2", 2)).Open(sealed, jellyfin1)

	if !errors.Is(err, secretbox.ErrUnknownKey) {
		t.Errorf("err = %v, want ErrUnknownKey", err)
	}
}

func TestSecretbox_RefusesBadRings(t *testing.T) {
	for name, keys := range map[string][]secretbox.Key{
		"no keys":      nil,
		"short key":    {{ID: "k1", Material: make([]byte, 16)}},
		"empty id":     {key("", 1)},
		"duplicate id": {key("k1", 1), key("k1", 2)},
	} {
		if _, err := secretbox.NewRing(keys...); err == nil {
			t.Errorf("%s: NewRing succeeded", name)
		}
	}
}
