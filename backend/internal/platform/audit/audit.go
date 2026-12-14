// Package audit appends audit events. Audit rows are written in the same transaction as the
// change they describe and the runtime roles can only insert and read them.
package audit

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Event is one audited action.
type Event struct {
	TenantID   *uuid.UUID
	PropertyID *uuid.UUID
	ActorID    *uuid.UUID
	Action     string
	TargetType string
	TargetID   string
	Reason     string
	Metadata   map[string]any
	RequestID  string
}

// Record inserts the event using tx.
func Record(ctx context.Context, tx pgx.Tx, e Event) error {
	if e.Metadata == nil {
		e.Metadata = map[string]any{}
	}
	var reason *string
	if e.Reason != "" {
		reason = &e.Reason
	}
	var target *string
	if e.TargetID != "" {
		target = &e.TargetID
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_events (id, tenant_id, property_id, actor_identity_id, action, target_type, target_id, reason, metadata, request_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		ids.New(), e.TenantID, e.PropertyID, e.ActorID, e.Action, e.TargetType, target, reason, e.Metadata, e.RequestID)
	return err
}

// Ptr returns a pointer to a UUID, or nil for uuid.Nil.
func Ptr(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
