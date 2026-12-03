package web

import (
	"context"

	"github.com/vavallee/tallyfin/internal/inbound"
)

// RecordAudit writes the event of an audited route. It is inbound.Config.Audit.
func (d Deps) RecordAudit(ctx context.Context, e inbound.AuditEvent) {}
