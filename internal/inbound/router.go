package inbound

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"
)

const (
	HandlerDeadline = time.Duration(0)
	WriteTimeout    = time.Duration(0)
	DefaultBodyCap  = 0
)

type Handler func(w http.ResponseWriter, r *http.Request) error

type Route struct {
	Method, Path string
	Handle       Handler
	BodyCap      int64
	AnyHost      bool
	Audit        string
}

type AuditEvent struct {
	Action    string
	Status    int
	RequestID string
	Client    Client
}

type Config struct {
	Routes         []Route
	Logger         *slog.Logger
	TrustedProxies []netip.Prefix
	AllowedHosts   []string
	CredentialLess func(context.Context) bool
	HSTS           bool
	Audit          func(context.Context, AuditEvent)
	Deadline       time.Duration
}

type Client struct {
	Addr            netip.Addr
	ViaTrustedProxy bool
	Proto           string
}

type Router struct{}

func New(Config) (*Router, error) { return &Router{}, errors.New("not implemented") }

func (*Router) ServeHTTP(http.ResponseWriter, *http.Request) {}

func (*Router) Stages() []string { return nil }

func ClientFrom(context.Context) Client { return Client{} }

func RequestID(context.Context) string { return "" }

func NewServer(string, http.Handler) *http.Server { return &http.Server{} }
