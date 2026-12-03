package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/inbound"
)

const (
	defaultPage = 50
	maxPage     = 200
)

// RecordAudit writes the event of an audited route. It is inbound.Config.Audit.
// The handler's Annotate names what the credential does not.
func (d Deps) RecordAudit(ctx context.Context, e inbound.AuditEvent) {
	who := inbound.PrincipalFrom(ctx)
	event := audit.Event{
		Action: e.Action, Outcome: audit.Success, RequestID: e.RequestID, Address: e.Client.Addr,
		AccountID: who.AccountID, TokenID: who.TokenID, Method: string(who.Method), Target: e.Subject.Target,
	}
	if e.Subject.AccountID != 0 {
		event.AccountID = e.Subject.AccountID
	}
	if e.Subject.Method != "" {
		event.Method = e.Subject.Method
	}
	if e.Status >= http.StatusBadRequest {
		event.Outcome = audit.Failure
	}
	d.Audit.Record(ctx, event)
}

type auditResponse struct {
	ID         int64     `json:"id"`
	OccurredAt time.Time `json:"occurredAt"`
	AccountID  int64     `json:"accountId,omitempty"`
	TokenID    int64     `json:"tokenId,omitempty"`
	AuthMethod string    `json:"authMethod,omitempty"`
	Address    string    `json:"address,omitempty"`
	Action     string    `json:"action"`
	Target     string    `json:"target,omitempty"`
	Outcome    string    `json:"outcome"`
	RequestID  string    `json:"requestId,omitempty"`
}

type auditCursor struct {
	Before int64 `json:"before"`
}

// pageRequest reads limit and cursor.
func pageRequest(r *http.Request) (before int64, limit int, err error) {
	query := r.URL.Query()
	limit = defaultPage
	if text := query.Get("limit"); text != "" {
		limit, err = strconv.Atoi(text)
		if err != nil || limit < 1 || limit > maxPage {
			return 0, 0, &inbound.Problem{
				Status: http.StatusBadRequest, Code: "validation_failed", Detail: "limit is 1 to 200.",
			}
		}
	}
	if text := query.Get("cursor"); text != "" {
		position, err := inbound.DecodeCursor[auditCursor](text)
		if err != nil {
			return 0, 0, err
		}
		before = position.Before
	}
	return before, limit, nil
}

func (d Deps) listAudit(w http.ResponseWriter, r *http.Request) error {
	before, limit, err := pageRequest(r)
	if err != nil {
		return err
	}
	// One more than asked for tells whether there is a next page.
	events, err := d.Audit.List(r.Context(), before, limit+1)
	if err != nil {
		return err
	}
	next := ""
	if len(events) > limit {
		events = events[:limit]
		if next, err = inbound.EncodeCursor(auditCursor{events[limit-1].ID}); err != nil {
			return err
		}
	}
	items := make([]auditResponse, len(events))
	for i, e := range events {
		items[i] = auditResponse{
			ID: e.ID, OccurredAt: e.Occurred, AccountID: e.AccountID, TokenID: e.TokenID, AuthMethod: e.Method,
			Action: e.Action, Target: e.Target, Outcome: e.Outcome, RequestID: e.RequestID,
		}
		if e.Address.IsValid() {
			items[i].Address = e.Address.String()
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, next))
}
