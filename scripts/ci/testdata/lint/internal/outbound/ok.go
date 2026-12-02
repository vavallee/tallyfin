// Package outbound is the API manager: the one place that builds clients.
package outbound

import (
	"crypto/tls"
	"net"
	"net/http"
)

var (
	_ = &http.Client{}
	_ = &http.Transport{}
	_ = &net.Dialer{}
	_ = net.Dial
	_ = tls.Dial
)
