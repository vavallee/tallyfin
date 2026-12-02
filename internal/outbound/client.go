package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
)

var (
	ErrRedirect     = errors.New("redirect")
	ErrBodyTooLarge = errors.New("too large")
	ErrResolve      = errors.New("resolve")
	ErrPortRefused  = errors.New("port")
)

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

type Redirects struct {
	SameOrigin bool
	MaxHops    int
}

type Config struct {
	Policy       netpolicy.Policy
	AllowedPorts []uint16
	Timeout      time.Duration
	BodyCap      int64
	Redirects    Redirects
	CABundle     []byte
	Resolver     Resolver
}

type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

type connectFunc func(ctx context.Context, network, address string) (net.Conn, error)

type Client struct{ connect connectFunc }

func NewClient(Config) (*Client, error) { return &Client{}, nil }

func (*Client) Do(*http.Request) (*Response, error) { return &Response{Header: http.Header{}}, nil }
