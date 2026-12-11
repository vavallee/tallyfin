// Package settings reads and writes the settings kept in the database, and only
// those declared here (C17, B32).
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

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

// ActivityRefreshSeconds is how often a play that only moved on is announced to
// the clients watching live activity (docs/SCOPE.md 3.13).
const ActivityRefreshSeconds = "activity.refresh_seconds"

// ImagesCache says whether pictures fetched from a server are kept on disk
// (docs/SCOPE.md 3.13).
const ImagesCache = "images.cache"

// GroupHistory joins resumed plays into one history row, and
// ResumeToleranceSeconds is how far back a resume may start (docs/SCOPE.md 5.2).
const (
	GroupHistory           = "history.group"
	ResumeToleranceSeconds = "history.resume_tolerance_seconds"
)

// TimeZone and WeekStart are how dates are read where an account has not said
// (docs/SCOPE.md L18).
const (
	TimeZone  = "locale.time_zone"
	WeekStart = "locale.week_start"
)

// Definitions are the settings of this build. Each arrives with the code that
// reads it, so that no setting can be changed to no effect.
func Definitions() []Definition {
	return append(homeDefinitions(), []Definition{{Key: ImagesCache, Kind: Bool, Default: true}, {Key: GroupHistory, Kind: Bool, Default: true}, {
		Key: ResumeToleranceSeconds, Kind: Int, Default: int64(60),
		Check: func(v any) error {
			if n, ok := v.(int64); !ok || n < 0 || n > 300 {
				return errors.New("must be from 0 to 300 seconds")
			}
			return nil
		},
	}, {
		Key: TimeZone, Kind: Text, Default: "UTC",
		Check: func(v any) error {
			name, _ := v.(string)
			if _, err := time.LoadLocation(name); err != nil || name == "" || name == "Local" {
				return errors.New("must be a time zone of the IANA database, such as Europe/London")
			}
			return nil
		},
	}, {
		Key: WeekStart, Kind: Text, Default: "monday",
		Check: func(v any) error {
			if day, _ := v.(string); day != "monday" && day != "saturday" && day != "sunday" {
				return errors.New("must be monday, saturday or sunday")
			}
			return nil
		},
	}, {
		Key: ActivityRefreshSeconds, Kind: Int, Default: int64(5),
		Check: func(v any) error {
			if n, _ := v.(int64); n < 1 || n > 300 {
				return errors.New("must be from 1 to 300 seconds")
			}
			return nil
		},
	}}...)
}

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

// maxLength bounds a text or secret value.
const maxLength = 4096

// Service is the settings of one set of definitions.
type Service struct {
	definitions map[string]Definition
	keys        []string // sorted
	store       Store
	ring        *secretbox.Ring
}

// New returns a Service.
func New(definitions []Definition, store Store, ring *secretbox.Ring) (*Service, error) {
	s := &Service{definitions: map[string]Definition{}, store: store, ring: ring}
	for _, d := range definitions {
		if _, twice := s.definitions[d.Key]; twice || d.Key == "" || !d.validDefault() {
			return nil, fmt.Errorf("setting %q needs a unique key, a known kind and a default of that kind", d.Key)
		}
		s.definitions[d.Key] = d
		s.keys = append(s.keys, d.Key)
	}
	slices.Sort(s.keys)
	return s, nil
}

func (d Definition) validDefault() bool {
	switch d.Default.(type) {
	case nil:
		return d.Kind == Secret
	case bool:
		return d.Kind == Bool
	case int64:
		return d.Kind == Int
	case string:
		return d.Kind == Text
	}
	return false
}

// parse reads a value of the definition's kind and checks it.
func (d Definition) parse(raw json.RawMessage) (any, error) {
	var value any
	var err error
	switch d.Kind {
	case Bool:
		value, err = decode[bool](raw, "true or false")
	case Int:
		value, err = decode[int64](raw, "a whole number")
	default:
		value, err = decode[string](raw, "text")
	}
	if err != nil {
		return nil, err
	}
	if text, ok := value.(string); ok && len(text) > maxLength {
		return nil, fmt.Errorf("must be at most %d bytes", maxLength)
	}
	if d.Check != nil {
		return value, d.Check(value)
	}
	return value, nil
}

func decode[T any](raw json.RawMessage, what string) (T, error) {
	var value T
	// Unmarshal accepts null for any type and would leave the zero value.
	if isNull(raw) || json.Unmarshal(raw, &value) != nil {
		return value, errors.New("must be " + what)
	}
	return value, nil
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// current is the stored value of a definition when it is still valid, else the
// default.
func (d Definition) current(stored map[string]json.RawMessage) any {
	if raw, ok := stored[d.Key]; ok {
		if value, err := d.parse(raw); err == nil {
			return value
		}
	}
	return d.Default
}

// List returns every declared setting, by key.
func (s *Service) List(ctx context.Context) ([]Item, error) {
	values, err := s.store.Values(ctx)
	if err != nil {
		return nil, err
	}
	secrets, err := s.store.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]Item, len(s.keys))
	for i, key := range s.keys {
		d := s.definitions[key]
		items[i] = Item{Key: key, Kind: d.Kind}
		if d.Kind == Secret {
			_, items[i].Configured = secrets[key]
		} else {
			items[i].Value = d.current(values)
		}
	}
	return items, nil
}

// Patch changes the named settings and returns the keys it changed. A null
// resets a setting or removes a secret; an empty secret keeps the stored one.
func (s *Service) Patch(ctx context.Context, patch map[string]json.RawMessage) ([]string, error) {
	changes := Changes{Set: map[string]json.RawMessage{}, SetSecrets: map[string]secretbox.Sealed{}}
	invalid := map[string]string{}
	var changed []string
	for key, raw := range patch {
		took, err := s.plan(&changes, key, raw)
		var refused refusal
		switch {
		case errors.As(err, &refused):
			invalid[key] = refused.Error()
		case err != nil:
			return nil, err
		case took:
			changed = append(changed, key)
		}
	}
	if len(invalid) > 0 {
		return nil, &Invalid{invalid}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	slices.Sort(changed)
	return changed, s.store.Apply(ctx, changes)
}

// refusal is why one value of a patch is not taken.
type refusal struct{ error }

// plan adds what one entry of a patch asks for, and reports whether it changes
// anything.
func (s *Service) plan(changes *Changes, key string, raw json.RawMessage) (bool, error) {
	d, known := s.definitions[key]
	switch {
	case !known:
		return false, refusal{errors.New("is not a setting")}
	case isNull(raw) && d.Kind == Secret:
		changes.RemoveSecrets = append(changes.RemoveSecrets, key)
		return true, nil
	case isNull(raw):
		changes.Reset = append(changes.Reset, key)
		return true, nil
	}
	value, err := d.parse(raw)
	switch {
	case d.Kind == Secret && value == "":
		return false, nil
	case err != nil:
		return false, refusal{err}
	case d.Kind == Secret:
		return true, s.seal(changes, key, value.(string))
	}
	encoded, err := json.Marshal(value)
	changes.Set[key] = encoded
	return true, err
}

func (s *Service) seal(changes *Changes, key, value string) error {
	sealed, err := s.ring.Seal([]byte(value), Binding(key))
	changes.SetSecrets[key] = sealed
	return err
}

// Value returns the value in force of a setting that is not a secret.
func (s *Service) Value(ctx context.Context, key string) (any, error) {
	d, known := s.definitions[key]
	if !known || d.Kind == Secret {
		return nil, fmt.Errorf("%q is not a readable setting", key)
	}
	values, err := s.store.Values(ctx)
	if err != nil {
		return nil, err
	}
	return d.current(values), nil
}

// Secret returns the stored value of a secret setting, nil when there is none.
func (s *Service) Secret(ctx context.Context, key string) ([]byte, error) {
	if d, known := s.definitions[key]; !known || d.Kind != Secret {
		return nil, fmt.Errorf("%q is not a secret setting", key)
	}
	secrets, err := s.store.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	sealed, stored := secrets[key]
	if !stored {
		return nil, nil
	}
	return s.ring.Open(sealed, Binding(key))
}
