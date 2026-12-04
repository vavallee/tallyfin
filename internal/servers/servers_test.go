package servers_test

import (
	"context"
	"testing"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
)

// plaintext is a gateway to a working server reached over public plain HTTP.
type plaintext struct{ servers.Gateway }

func answer(req outbound.Request) (*outbound.Response, error) {
	body := map[string]string{
		"/System/Info/Public":           `{"Id":"s","Version":"12.4.0","StartupWizardCompleted":true}`,
		"/System/Info":                  `{"Id":"s","Version":"12.4.0","StartupWizardCompleted":true}`,
		"/System/Configuration":         `{"MaxResumePct":90}`,
		"/System/Configuration/network": `{}`,
	}[req.Path]
	return &outbound.Response{Status: 200}, req.Parse([]byte(body))
}

func (plaintext) Do(_ context.Context, _ int64, req outbound.Request) (*outbound.Response, error) {
	return answer(req)
}

func (plaintext) Probe(_ context.Context, _ int64, req outbound.Request) (*outbound.Response, error) {
	return answer(req)
}

func (plaintext) PlaintextToPublic(context.Context, int64) (bool, error) { return true, nil }

// kept holds the one server added.
type kept struct {
	servers.Store
	server servers.Server
}

func (k *kept) Add(_ context.Context, s servers.Server, _ netpolicy.URL) (int64, error) {
	k.server = s
	return 1, nil
}

func (k *kept) Get(context.Context, int64) (servers.Server, error) { return k.server, nil }

type unused struct{ servers.Upstreams }

func (unused) Create(context.Context, string, netpolicy.URL, netpolicy.Policy, []byte) (int64, error) {
	return 1, nil
}
func (unused) SetCredential(context.Context, int64, string, string, []byte) error { return nil }
func (unused) Upstream(context.Context, int64) (upstream.Record, error) {
	return upstream.Record{}, nil
}

func TestServers_PlainHTTPToPublicAddressWarns(t *testing.T) {
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	service := servers.New(&kept{}, unused{}, plaintext{}, ring)

	got, err := service.Add(t.Context(), servers.Input{URL: "http://jellyfin.example.org", APIKey: "k"})

	if err != nil || !got.PlaintextPublic {
		t.Errorf("%+v %v", got, err)
	}
}
