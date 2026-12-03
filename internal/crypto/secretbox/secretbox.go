// Package secretbox encrypts the secrets Tallyfin stores, with AES-256-GCM
// under an operator-held keyring (docs/ARCHITECTURE.md 2.6).
//
// Each ciphertext is bound to its key id, its credential type and the row that
// owns it. Copying a ciphertext to another upstream therefore fails to
// decrypt, so someone who can write to the database but has no key cannot make
// Tallyfin send one server's credential to another address.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
)

var (
	// ErrUnknownKey means no key in the ring has the ciphertext's key id.
	ErrUnknownKey = errors.New("ciphertext was sealed under a key that is not in the keyring")
	// ErrDecrypt means the ciphertext is damaged or belongs to something else.
	ErrDecrypt = errors.New("ciphertext does not decrypt for this owner and type")
)

const keyBytes = 32

// Key is a keyring entry.
type Key struct {
	ID       string
	Material []byte
}

// Binding names what a secret belongs to.
type Binding struct {
	Type    string // the credential type, or "setting:" and a key
	OwnerID int64  // the upstream that uses it; zero for a setting
}

// Sealed is an encrypted secret as it is stored.
type Sealed struct {
	KeyID      string
	Ciphertext []byte // nonce, ciphertext and tag
}

// Ring seals under its first key and opens under any of its keys.
type Ring struct {
	activeID string
	aeads    map[string]cipher.AEAD
}

// NewRing builds a ring from the active key followed by retired ones.
func NewRing(keys ...Key) (*Ring, error) {
	if len(keys) == 0 {
		return nil, errors.New("the keyring is empty")
	}
	ring := &Ring{activeID: keys[0].ID, aeads: make(map[string]cipher.AEAD, len(keys))}
	for _, key := range keys {
		if key.ID == "" || ring.aeads[key.ID] != nil {
			return nil, fmt.Errorf("key id %q is empty or repeated", key.ID)
		}
		aead, err := newAEAD(key.Material)
		if err != nil {
			return nil, fmt.Errorf("key %s: %w", key.ID, err)
		}
		ring.aeads[key.ID] = aead
	}
	return ring, nil
}

func newAEAD(material []byte) (cipher.AEAD, error) {
	if len(material) != keyBytes {
		return nil, fmt.Errorf("want %d bytes, got %d", keyBytes, len(material))
	}
	block, err := aes.NewCipher(material)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// ActiveID is the id of the key new values are sealed under.
func (r *Ring) ActiveID() string { return r.activeID }

// Seal encrypts plaintext for the owner b names.
func (r *Ring) Seal(plaintext []byte, b Binding) (Sealed, error) {
	aead := r.aeads[r.activeID]
	ciphertext := aead.Seal(nil, nil, plaintext, additionalData(r.activeID, b))
	return Sealed{KeyID: r.activeID, Ciphertext: ciphertext}, nil
}

// Open decrypts s, which must have been sealed for b.
func (r *Ring) Open(s Sealed, b Binding) ([]byte, error) {
	aead, ok := r.aeads[s.KeyID]
	if !ok {
		return nil, fmt.Errorf("%w: key %q", ErrUnknownKey, s.KeyID)
	}
	plaintext, err := aead.Open(nil, nil, s.Ciphertext, additionalData(s.KeyID, b))
	if err != nil {
		return nil, fmt.Errorf("%w: type %s, owner %d", ErrDecrypt, b.Type, b.OwnerID)
	}
	return plaintext, nil
}

// additionalData is authenticated with each ciphertext. The quoted fields keep
// different bindings from producing the same bytes.
func additionalData(keyID string, b Binding) []byte {
	return fmt.Appendf(nil, "tallyfin-secret-v1 %q %q %d", keyID, b.Type, b.OwnerID)
}
