// Package settings reads and writes the settings kept in the database, and only
// those declared here (C17, B32).
package settings

import (
	"context"
	"encoding/json"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
)

// Kind is the type of a setting's value.
type Kind string

// The kinds. A Secret is stored encrypted and never returned by List.
const (
	Bool   Kind = "bool"
	Int    Kind = "int"
	Text   Kind = "text"
	Secret Kind = "secret"
)

// Definition declares one setting.
type Definition struct {
	Key     string
	Kind    Kind
	Default any             // bool, int64 or string; nil for a secret
	Check   func(any) error // of a value of the kind; nil accepts any
}

// Definitions are the settings of this build. Each arrives with the code that
// reads it, so that no setting can be changed to no effect.
func Definitions() []Definition { return nil }

// Item is a setting as shown.
type Item struct {
	Key        string
	Kind       Kind
	Value      any  // nil for a secret
	Configured bool // a secret has a stored value
}

// Changes is what one write does, all of it or none.
type Changes struct {
	Set           map[string]json.RawMessage
	Reset         []string
	SetSecrets    map[string]secretbox.Sealed
	RemoveSecrets []string
}

// Store keeps settings.
type Store interface {
	Values(ctx context.Context) (map[string]json.RawMessage, error)
	Secrets(ctx context.Context) (map[string]secretbox.Sealed, error)
	Apply(ctx context.Context, changes Changes) error
}

// Invalid says what is wrong with a change, by key.
type Invalid struct{ Fields map[string]string }

func (e *Invalid) Error() string { return "some settings are not valid" }

// Binding is what a secret setting is encrypted for.
func Binding(key string) secretbox.Binding { return secretbox.Binding{Type: "setting:" + key} }

// Service is the settings of one set of definitions.
type Service struct{}

// New returns a Service.
func New(definitions []Definition, store Store, ring *secretbox.Ring) (*Service, error) {
	return &Service{}, nil
}

// List returns every declared setting, by key.
func (s *Service) List(ctx context.Context) ([]Item, error) { return nil, nil }

// Patch changes the named settings and returns the keys it changed. A null
// resets a setting or removes a secret; an empty secret keeps the stored one.
func (s *Service) Patch(ctx context.Context, patch map[string]json.RawMessage) ([]string, error) {
	return nil, nil
}

// Value returns the value in force of a setting that is not a secret.
func (s *Service) Value(ctx context.Context, key string) (any, error) { return nil, nil }

// Secret returns the stored value of a secret setting, nil when there is none.
func (s *Service) Secret(ctx context.Context, key string) ([]byte, error) { return nil, nil }
