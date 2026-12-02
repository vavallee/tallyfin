package config

import "log/slog"

const redacted = "[redacted]"

// Secret holds a credential. Every way of printing it (fmt verbs, JSON, slog)
// yields "[redacted]"; only Reveal returns the bytes.
type Secret struct{ value []byte }

// Reveal returns the secret bytes. Call it only where the bytes are used.
func (s Secret) Reveal() []byte { return s.value }

// Len returns the number of bytes in the secret.
func (s Secret) Len() int { return len(s.value) }

// IsSet reports whether the secret has a value.
func (s Secret) IsSet() bool { return len(s.value) > 0 }

func (Secret) String() string                { return redacted }
func (Secret) GoString() string              { return redacted }
func (Secret) LogValue() slog.Value          { return slog.StringValue(redacted) }
func (Secret) MarshalJSON() ([]byte, error)  { return []byte(`"` + redacted + `"`), nil }
func (Keyring) String() string               { return redacted }
func (Keyring) GoString() string             { return redacted }
func (Keyring) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (Keyring) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// Key is one keyring entry: an id stored with each ciphertext, and 32 bytes of
// AES-256 key material.
type Key struct {
	ID       string
	Material Secret
}

// Keyring is the ordered set of encryption keys. The first is active and
// encrypts new values; the rest still decrypt values written under them.
type Keyring struct{ keys []Key }

// Active returns the key new ciphertexts are written under.
func (k Keyring) Active() Key { return k.keys[0] }

// Keys returns every key, the active one first.
func (k Keyring) Keys() []Key { return append([]Key(nil), k.keys...) }

// IsSet reports whether the keyring has a key.
func (k Keyring) IsSet() bool { return len(k.keys) > 0 }
