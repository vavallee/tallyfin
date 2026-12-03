// Package auth signs people in: passwords, sessions and first-run setup.
package auth

import (
	"context"
	"errors"
)

// Params are the argon2id costs of a hash.
type Params struct {
	MemoryKiB, Iterations uint32
	Parallelism           uint8
}

// DefaultParams is what new hashes are made with (docs/ARCHITECTURE.md 3.2).
var DefaultParams = Params{}

// The bounds of a password, in bytes.
const (
	MinPasswordBytes = 12
	MaxPasswordBytes = 256
)

// The ways hashing can refuse.
var (
	ErrPasswordLength = errors.New("password must be between 12 and 256 bytes")
	ErrBusy           = errors.New("too many passwords are being checked at once")
)

// Hasher hashes and checks passwords, a few at a time.
type Hasher struct{}

// NewHasher returns a hasher making hashes with these costs.
func NewHasher(Params) *Hasher { return &Hasher{} }

// Hash returns the encoded hash of password.
func (h *Hasher) Hash(context.Context, string) (string, error) { return "", nil }

// Verify reports whether password matches the encoded hash, and whether the
// hash should be replaced. An empty encoded hash, for an account that does not
// exist, costs as much as a real one and never matches.
func (h *Hasher) Verify(context.Context, string, string) (ok, rehash bool, err error) {
	return false, false, nil
}
