// Package netpolicy decides which addresses and URLs outbound requests may use.
package netpolicy

import (
	"errors"
	"net/netip"
	"net/url"
)

type Policy string

const (
	OperatorService Policy = "operator-service"
	Public          Policy = "public"
)

var ErrAddressRefused = errors.New("refused")

func (Policy) Check(netip.Addr) error { return nil }

type URL struct{ s string }

func (u URL) String() string { return u.s }

func ParseURL(string, Policy) (URL, error) { return URL{}, nil }

func CheckTarget(*url.URL, Policy) error { return nil }
