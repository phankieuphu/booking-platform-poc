// Package outbox writes integration events in the same transaction as the business change and
// provides the worker that delivers them with bounded retries and idempotent handlers.
package outbox

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Event types.
const (
	BookingConfirmed        = "booking.confirmed"
	ReservationCancelled    = "reservation.cancelled"
	PaymentCaptureRequested = "payment.capture_requested"
	RefundRequested         = "payment.refund_requested"
	ReceiptIssued           = "receipt.issued"
	StockLow                = "stock.low"
)

// Enqueue inserts a pending event. It must be called with the transaction of the business change.
func Enqueue(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, eventType, aggregateType string, aggregateID uuid.UUID, payload map[string]any) (uuid.UUID, error) {
	id := ids.New()
	if payload == nil {
		payload = map[string]any{}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO outbox_events (tenant_id, id, event_type, aggregate_type, aggregate_id, payload)
		VALUES ($1, $2, $3, $4, $5, $6)`, tenantID, id, eventType, aggregateType, aggregateID, payload)
	return id, err
}
