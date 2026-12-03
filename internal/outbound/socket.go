package outbound

import (
	"context"
	"errors"
	"net/http"

	"github.com/coder/websocket"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/redact"
)

// Socket is an open websocket to an upstream. Any error from it ends it.
type Socket struct {
	id   int64
	conn *websocket.Conn
}

// Dial opens a websocket under the same policy as Do: the same gates, the same
// guarded transport and credential, one attempt. Only the handshake counts
// against the timeout, the concurrency limit and the record; the caller decides
// when to dial again. Of req, only Path and Query are used.
func (m *Manager) Dial(ctx context.Context, id int64, req Request) (*Socket, error) {
	t, address, err := m.begin(ctx, id, Request{Path: req.Path, Query: req.Query})
	if err != nil {
		return nil, err
	}
	if t.policy.MessageCap == 0 {
		return nil, failed(id, upstream.NotConfigured, errors.New("this kind of upstream has no websocket"))
	}
	release, err := m.pass(ctx, t)
	if err != nil {
		return nil, err
	}
	defer release()
	started := m.cfg.Clock.Now()
	conn, result := t.handshake(ctx, address, m)
	m.metrics.observe(t, result.verdict.Outcome, m.cfg.Clock.Now().Sub(started))
	m.record(ctx, t, result)
	if result.err != nil {
		return nil, result.err
	}
	conn.SetReadLimit(t.policy.MessageCap)
	return &Socket{id: id, conn: conn}, nil
}

// handshake sends the upgrade request and classifies the answer.
func (t *target) handshake(ctx context.Context, address string, m *Manager) (*websocket.Conn, attempt) {
	out, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, transportFailure(t.id, redact.Error(err))
	}
	if err := netpolicy.CheckTarget(out.URL, t.client.cfg.Policy); err != nil {
		return nil, transportFailure(t.id, err)
	}
	conn, response, err := websocket.Dial(ctx, address, &websocket.DialOptions{ //nolint:bodyclose // the library closes it
		HTTPClient: t.client.http, HTTPHeader: t.header.Clone(),
	})
	switch {
	case err == nil:
		return conn, attempt{response: &Response{Status: http.StatusSwitchingProtocols}, verdict: upstream.Verdict{Outcome: upstream.OK}}
	case response == nil:
		return nil, transportFailure(t.id, err)
	}
	return nil, refusedUpgrade(t.id, response, m)
}

// refusedUpgrade classifies an answer that was not a websocket.
func refusedUpgrade(id int64, response *http.Response, m *Manager) attempt {
	verdict := upstream.Classify(upstream.Answer{
		Status: response.StatusCode, Header: response.Header, CredentialMustReach: true,
	}, m.cfg.Clock.Now())
	if verdict.Outcome == upstream.OK || verdict.Outcome == upstream.NotModified {
		verdict = upstream.Verdict{Outcome: upstream.Invalid}
	}
	err := failed(id, verdict.Outcome, errors.New("the websocket was not accepted"))
	err.Status = response.StatusCode
	return attempt{response: &Response{Status: response.StatusCode}, verdict: verdict, err: err}
}

// Read returns the next message. Ending ctx ends the socket too.
func (s *Socket) Read(ctx context.Context) ([]byte, error) {
	_, data, err := s.conn.Read(ctx)
	if err != nil {
		return nil, s.failure(err)
	}
	return data, nil
}

// Write sends a text message.
func (s *Socket) Write(ctx context.Context, message []byte) error {
	if err := s.conn.Write(ctx, websocket.MessageText, message); err != nil {
		return s.failure(err)
	}
	return nil
}

func (s *Socket) failure(err error) error {
	outcome := upstream.Unavailable
	if errors.Is(err, websocket.ErrMessageTooBig) {
		outcome = upstream.TooLarge
	}
	return failed(s.id, outcome, err)
}

// Close drops the connection without waiting for the server's agreement, which
// a dead server never gives.
func (s *Socket) Close() error { return s.conn.CloseNow() }
