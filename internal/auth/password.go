// Package auth signs people in: passwords, sessions and first-run setup.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id costs of a hash.
type Params struct {
	MemoryKiB, Iterations uint32
	Parallelism           uint8
}

// DefaultParams is what new hashes are made with (docs/ARCHITECTURE.md 3.2).
var DefaultParams = Params{MemoryKiB: 64 * 1024, Iterations: 3, Parallelism: 2}

// The bounds of a password, in bytes.
const (
	MinPasswordBytes = 12
	MaxPasswordBytes = 256
)

const (
	concurrentHashes = 4 // each holds MemoryKiB while it runs (B16)
	saltBytes        = 16
	hashBytes        = 32
)

// The ways hashing can refuse.
var (
	ErrPasswordLength = errors.New("password must be between 12 and 256 bytes")
	ErrBusy           = errors.New("too many passwords are being checked at once")
)

// Hasher hashes and checks passwords, a few at a time.
type Hasher struct {
	params Params
	slots  chan struct{}
	// dummy is checked in place of a missing account's hash, so that an unknown
	// username takes as long as a wrong password.
	dummy stored
}

// NewHasher returns a hasher making hashes with these costs.
func NewHasher(params Params) *Hasher {
	salt, hash := make([]byte, saltBytes), make([]byte, hashBytes)
	_, _ = rand.Read(salt) // crypto/rand.Read does not fail
	_, _ = rand.Read(hash) // nothing hashes to random bytes
	return &Hasher{params: params, slots: make(chan struct{}, concurrentHashes), dummy: stored{params, salt, hash}}
}

// Hash returns the encoded hash of password.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	if len(password) < MinPasswordBytes || len(password) > MaxPasswordBytes {
		return "", ErrPasswordLength
	}
	salt := make([]byte, saltBytes)
	_, _ = rand.Read(salt)
	hash, err := h.derive(ctx, password, h.params, salt, hashBytes)
	if err != nil {
		return "", err
	}
	return stored{h.params, salt, hash}.String(), nil
}

// Verify reports whether password matches the encoded hash, and whether the
// hash should be replaced. An empty or unusable encoded hash, as for an account
// that does not exist, costs as much as a real one and never matches.
func (h *Hasher) Verify(ctx context.Context, encoded, password string) (ok, rehash bool, err error) {
	if len(password) > MaxPasswordBytes {
		return false, false, nil
	}
	want, usable := parse(encoded)
	if !usable {
		want = h.dummy
	}
	got, err := h.derive(ctx, password, want.params, want.salt, len(want.hash))
	if err != nil || !usable || subtle.ConstantTimeCompare(got, want.hash) != 1 {
		return false, false, err
	}
	return true, want.params != h.params, nil
}

func (h *Hasher) derive(ctx context.Context, password string, p Params, salt []byte, length int) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ErrBusy
	}
	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ErrBusy
	}
	defer func() { <-h.slots }()
	// #nosec G115 -- length is hashBytes or the length parse has bounded.
	return argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, uint32(length)), nil
}

// stored is a decoded password hash.
type stored struct {
	params     Params
	salt, hash []byte
}

func (s stored) String() string {
	return fmt.Sprintf("argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		s.params.MemoryKiB, s.params.Iterations, s.params.Parallelism,
		base64.RawStdEncoding.EncodeToString(s.salt), base64.RawStdEncoding.EncodeToString(s.hash))
}

// The costs accepted from a stored hash. Below, checking is too cheap to
// protect anything; above, one sign-in could exhaust memory.
const (
	minMemoryKiB, maxMemoryKiB = 8 * 1024, 256 * 1024
	maxIterations              = 10
	maxParallelism             = 8
	minHashBytes, maxBytes     = 16, 64
)

func parse(encoded string) (stored, bool) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 {
		return stored{}, false
	}
	var s stored
	var version int
	p := &s.params
	if _, err := fmt.Sscanf(parts[1]+" "+parts[2], "v=%d m=%d,t=%d,p=%d", &version, &p.MemoryKiB, &p.Iterations, &p.Parallelism); err != nil {
		return stored{}, false
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[3])
	hash, hashErr := base64.RawStdEncoding.DecodeString(parts[4])
	s.salt, s.hash = salt, hash
	// Re-encoding catches trailing text that Sscanf ignores.
	return s, saltErr == nil && hashErr == nil && s.String() == encoded && s.trusted()
}

func (s stored) trusted() bool {
	p := s.params
	return p.MemoryKiB >= minMemoryKiB && p.MemoryKiB <= maxMemoryKiB &&
		p.Iterations >= 1 && p.Iterations <= maxIterations &&
		p.Parallelism >= 1 && p.Parallelism <= maxParallelism &&
		len(s.salt) >= 8 && len(s.salt) <= maxBytes &&
		len(s.hash) >= minHashBytes && len(s.hash) <= maxBytes
}
