// Package jellyfin is an adapter that must not build its own transport.
package jellyfin

import (
	"crypto/tls"
	"net"
	nethttp "net/http"
)

// Name exists so importers have something to refer to.
const Name = "jellyfin"

var (
	_ = &nethttp.Client{}     // want "forbidigo"
	_ = &nethttp.Transport{}  // want "forbidigo"
	_ = nethttp.DefaultClient // want "forbidigo"
	_ = &net.Dialer{}         // want "forbidigo"
	_ = net.Dial              // want "forbidigo"
	_ = net.DialTimeout       // want "forbidigo"
	_ = tls.Dial              // want "forbidigo"
	_ = tls.DialWithDialer    // want "forbidigo"
	_ = nethttp.MethodGet
	_ = nethttp.NewRequest
)
