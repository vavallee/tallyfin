package outbound

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

var ErrNoUpstream = errors.New("no such upstream")

type Registry interface {
	Upstream(ctx context.Context, id int64) (upstream.Record, error)
}

type States interface {
	LoadState(ctx context.Context, id int64) (upstream.State, error)
	SaveState(ctx context.Context, id int64, s upstream.State) error
}

type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type Events interface {
	Refused(ctx context.Context, id int64)
	Unhealthy(ctx context.Context, id int64, outcome upstream.Outcome)
}

type ManagerConfig struct {
	Registry  Registry
	States    States
	Secrets   *secretbox.Ring
	MACs      *mac.Ring
	Clock     Clock
	Events    Events
	Metrics   prometheus.Registerer
	Version   string
	InstallID string
	Contact   string
}

type Request struct {
	Method              string
	Path                string
	Query               map[string][]string
	Header              http.Header
	Body                []byte
	CredentialMustReach bool
	NonJSONMeansUpgrade bool
	Refusal             func(status int, body []byte) upstream.Refusal
	Parse               func(body []byte) error
}

type Error struct {
	Outcome  upstream.Outcome
	OwnLimit bool
	Detail   string
}

func (e *Error) Error() string { return string(e.Outcome) }

func OutcomeOf(error) upstream.Outcome { return "" }

type Manager struct{}

func NewManager(ManagerConfig) (*Manager, error) { return &Manager{}, nil }

func (*Manager) Do(context.Context, int64, Request) (*Response, error) {
	return &Response{}, nil
}

func (*Manager) Probe(context.Context, int64, Request) (*Response, error) {
	return &Response{}, nil
}
