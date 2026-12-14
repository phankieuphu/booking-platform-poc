// Package worker delivers outbox events and runs periodic maintenance. Every event is processed in
// a transaction scoped to the event's tenant (RLS applies exactly as in the API). Handlers are
// idempotent: payment reconciliation relies on the provider's operation-ID idempotency and the
// operation row lock, and notification handlers record (event, handler) in processed_events in the
// same transaction as their side effect. Failures retry with exponential backoff up to the
// event's max_attempts, then the event is marked dead for operator attention.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/booking"
	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/cache"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Worker processes the outbox.
type Worker struct {
	DB        *db.DB
	Payments  *billing.Payments
	Clock     clock.Clock
	Cache     *cache.Cache
	BatchSize int
	Lease     time.Duration
}

// Event is a claimed outbox event.
type Event struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	Type        string
	Attempts    int
	MaxAttempts int
	Payload     map[string]any
}

// Run polls until ctx is cancelled. Holds are swept every sweepEvery.
func (w *Worker) Run(ctx context.Context, poll, sweepEvery time.Duration) {
	t := time.NewTicker(poll)
	defer t.Stop()
	lastSweep := time.Time{}
	for {
		if time.Since(lastSweep) >= sweepEvery {
			if n, err := w.SweepHolds(ctx); err != nil {
				slog.Error("hold sweep failed", "err", err)
			} else if n > 0 {
				slog.Info("expired holds released", "allocations", n)
			}
			lastSweep = time.Now()
		}
		for {
			n, err := w.ProcessBatch(ctx)
			if err != nil {
				slog.Error("outbox batch failed", "err", err)
				break
			}
			if n < w.batch() {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *Worker) batch() int {
	if w.BatchSize <= 0 {
		return 20
	}
	return w.BatchSize
}

// ProcessBatch claims and processes one batch, returning how many events were claimed.
func (w *Worker) ProcessBatch(ctx context.Context) (int, error) {
	lease := w.Lease
	if lease <= 0 {
		lease = time.Minute
	}
	var events []Event
	err := w.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, tenant_id, event_type, attempts, max_attempts FROM app_claim_outbox_events($1, $2)`,
			w.batch(), int(lease.Seconds()))
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
			var e Event
			err := r.Scan(&e.ID, &e.TenantID, &e.Type, &e.Attempts, &e.MaxAttempts)
			return e, err
		})
		return err
	})
	if err != nil {
		return 0, err
	}
	for _, ev := range events {
		w.handle(ctx, ev)
	}
	return len(events), nil
}

func (w *Worker) scope(ev Event) db.Scope { return db.Scope{TenantID: ev.TenantID} }

func (w *Worker) handle(ctx context.Context, ev Event) {
	err := w.DB.InTenant(ctx, w.scope(ev), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT payload FROM outbox_events WHERE id = $1`, ev.ID).Scan(&ev.Payload)
	})
	if err == nil {
		err = w.dispatch(ctx, ev)
	}
	if err != nil {
		w.fail(ctx, ev, err)
		return
	}
	slog.Debug("outbox event processed", "eventId", ev.ID, "type", ev.Type)
}

// ErrUnknownEvent marks events no handler understands; they go straight to dead.
var ErrUnknownEvent = errors.New("unknown event type")

func (w *Worker) dispatch(ctx context.Context, ev Event) error {
	switch ev.Type {
	case outbox.PaymentCaptureRequested, outbox.RefundRequested:
		opID, err := payloadID(ev, "operationId")
		if err != nil {
			return err
		}
		if err := w.Payments.Process(ctx, ev.TenantID, opID); err != nil {
			return err
		}
		return w.complete(ctx, ev, "", nil)
	case outbox.BookingConfirmed, outbox.ReservationCancelled, outbox.ReceiptIssued, outbox.StockLow:
		return w.complete(ctx, ev, "notify", w.notify)
	}
	return ErrUnknownEvent
}

// complete runs an optional side effect guarded by processed_events and marks the event done, all
// in one tenant transaction.
func (w *Worker) complete(ctx context.Context, ev Event, handler string, effect func(context.Context, pgx.Tx, Event) error) error {
	return w.DB.InTenant(ctx, w.scope(ev), func(ctx context.Context, tx pgx.Tx) error {
		if effect != nil {
			tag, err := tx.Exec(ctx, `INSERT INTO processed_events (tenant_id, event_id, handler) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
				ev.TenantID, ev.ID, handler)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 { // first delivery of this event to this handler
				if err := effect(ctx, tx, ev); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `UPDATE outbox_events SET status = 'done', processed_at = now(), locked_until = NULL, last_error = NULL WHERE id = $1`, ev.ID)
		return err
	})
}

// fail schedules a retry with exponential backoff, or marks the event dead after max attempts.
func (w *Worker) fail(ctx context.Context, ev Event, cause error) {
	dead := ev.Attempts >= ev.MaxAttempts || errors.Is(cause, ErrUnknownEvent)
	backoff := time.Duration(1<<min(ev.Attempts, 8)) * time.Second
	if backoff > 5*time.Minute {
		backoff = 5 * time.Minute
	}
	level := slog.LevelWarn
	if dead {
		level = slog.LevelError
	}
	slog.Log(ctx, level, "outbox event failed", "eventId", ev.ID, "type", ev.Type, "attempt", ev.Attempts, "dead", dead, "err", cause)
	err := w.DB.InTenant(context.WithoutCancel(ctx), w.scope(ev), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE outbox_events SET status = CASE WHEN $2 THEN 'dead' ELSE 'pending' END,
			available_at = now() + make_interval(secs => $3), locked_until = NULL, last_error = left($4, 1000) WHERE id = $1`,
			ev.ID, dead, backoff.Seconds(), cause.Error())
		return err
	})
	if err != nil {
		slog.Error("could not record outbox failure", "eventId", ev.ID, "err", err)
	}
}

func payloadID(ev Event, key string) (uuid.UUID, error) {
	s, _ := ev.Payload[key].(string)
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("event %s: invalid %s", ev.ID, key)
	}
	return id, nil
}

// notify writes the outbound notification for an event (the POC's stand-in for email delivery).
func (w *Worker) notify(ctx context.Context, tx pgx.Tx, ev Event) error {
	var recipient *string
	var subject string
	payload := ev.Payload
	switch ev.Type {
	case outbox.BookingConfirmed, outbox.ReservationCancelled:
		resID, err := payloadID(ev, "reservationId")
		if err != nil {
			return err
		}
		var ref, prop string
		if err := tx.QueryRow(ctx, `SELECT r.booking_reference, p.name, g.email FROM reservations r JOIN properties p ON p.id = r.property_id
			JOIN guests g ON g.id = r.primary_guest_id WHERE r.id = $1`, resID).Scan(&ref, &prop, &recipient); err != nil {
			return err
		}
		subject = "Your booking " + ref + " at " + prop + " is confirmed"
		if ev.Type == outbox.ReservationCancelled {
			subject = "Your booking " + ref + " at " + prop + " was cancelled"
		}
	case outbox.ReceiptIssued:
		receiptID, err := payloadID(ev, "receiptId")
		if err != nil {
			return err
		}
		var number string
		if err := tx.QueryRow(ctx, `SELECT rc.receipt_number, g.email FROM receipts rc JOIN folios f ON f.id = rc.folio_id
			LEFT JOIN guests g ON g.id = f.guest_id WHERE rc.id = $1`, receiptID).Scan(&number, &recipient); err != nil {
			return err
		}
		subject = "Receipt " + number
	case outbox.StockLow:
		var prop string
		propertyID, _ := payload["propertyId"].(string)
		if err := tx.QueryRow(ctx, `SELECT name, contact_email FROM properties WHERE id = $1`, propertyID).Scan(&prop, &recipient); err != nil {
			return err
		}
		subject = "Low stock alert at " + prop
	}
	_, err := tx.Exec(ctx, `INSERT INTO notifications (tenant_id, id, event_id, kind, recipient, subject, payload)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (event_id, kind) DO NOTHING`,
		ev.TenantID, ids.New(), ev.ID, ev.Type, recipient, subject, payload)
	return err
}

// SweepHolds releases expired holds for every active tenant, each in its own tenant transaction.
func (w *Worker) SweepHolds(ctx context.Context) (int64, error) {
	var tenants []uuid.UUID
	err := w.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT app_active_tenant_ids()`)
		if err != nil {
			return err
		}
		tenants, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	if err != nil {
		return 0, err
	}
	var total int64
	for _, t := range tenants {
		var props []uuid.UUID
		err := w.DB.InTenant(ctx, db.Scope{TenantID: t}, func(ctx context.Context, tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT DISTINCT property_id FROM holds WHERE status = 'active' AND expires_at <= $1`, w.Clock.Now())
			if err != nil {
				return err
			}
			if props, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
				return err
			}
			n, err := booking.ExpireAllHolds(ctx, tx, w.Clock.Now())
			total += n
			return err
		})
		if err != nil {
			return total, err
		}
		for _, p := range props {
			w.Cache.Bump(ctx, "avail:"+p.String())
		}
	}
	return total, nil
}
