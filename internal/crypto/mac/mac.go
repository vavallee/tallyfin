// Package mac computes HMAC-SHA256 with a separate key per purpose, all derived
// from the session key, so that a value made for one purpose is never accepted
// for another (C7).
package mac

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

// Purpose names what a MAC protects.
type Purpose string

// The purposes. Changing a value invalidates every MAC made under it.
const (
	Sessions Purpose = "sessions"
	CSRF     Purpose = "csrf"
	Tokens   Purpose = "tokens"
	Setup    Purpose = "setup"
	// UpstreamState identifies the credential a hold or quota belongs to.
	UpstreamState Purpose = "upstream-state"
)

const minMasterBytes = 32

// Sum is a MAC with the id of the key that made it, as it is stored.
type Sum struct {
	KeyID string
	MAC   []byte
}

type master struct {
	id   string
	keys map[Purpose][]byte
}

// Ring computes under its first master key and verifies under any of them.
type Ring struct{ masters []master }

// NewRing derives the purpose keys of the active master and of retired ones.
func NewRing(masters ...[]byte) (*Ring, error) {
	if len(masters) == 0 {
		return nil, errors.New("no master key")
	}
	ring := &Ring{}
	for _, secret := range masters {
		derived, err := derive(secret)
		if err != nil {
			return nil, err
		}
		ring.masters = append(ring.masters, derived)
	}
	return ring, nil
}

func derive(secret []byte) (master, error) {
	if len(secret) < minMasterBytes {
		return master{}, fmt.Errorf("master key needs at least %d bytes", minMasterBytes)
	}
	// The id is public: it is derived under its own label and reveals nothing
	// but which values share a key.
	id, err := hkdf.Key(sha256.New, secret, nil, "tallyfin key id", 4)
	if err != nil {
		return master{}, err
	}
	m := master{id: hex.EncodeToString(id), keys: map[Purpose][]byte{}}
	for _, purpose := range []Purpose{Sessions, CSRF, Tokens, Setup, UpstreamState} {
		m.keys[purpose], err = hkdf.Key(sha256.New, secret, nil, "tallyfin hmac "+string(purpose), sha256.Size)
		if err != nil {
			return master{}, err
		}
	}
	return m, nil
}

// Sum computes the MAC of message for purpose under the active master.
func (r *Ring) Sum(purpose Purpose, message []byte) Sum {
	active := r.masters[0]
	return Sum{KeyID: active.id, MAC: compute(active.keys[purpose], message)}
}

// Verify reports whether sum is the MAC of message for purpose.
func (r *Ring) Verify(purpose Purpose, message []byte, sum Sum) bool {
	for _, m := range r.masters {
		if m.id == sum.KeyID {
			return hmac.Equal(sum.MAC, compute(m.keys[purpose], message))
		}
	}
	return false
}

func compute(key, message []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(message)
	return h.Sum(nil)
}
