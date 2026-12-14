package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
	"github.com/rontech/booking-platform-poc/backend/internal/worker"
)

func newWorker(e *testutil.Env, p *billing.Payments) *worker.Worker {
	if p == nil {
		p = e.Payments
	}
	return &worker.Worker{DB: e.DB, Payments: p, Clock: e.Clock, Cache: e.Cache, BatchSize: 50}
}

// drain processes batches until none are claimable (events with a future available_at wait).
func drain(t *testing.T, w *worker.Worker) {
	t.Helper()
	for i := 0; i < 20; i++ {
		n, err := w.ProcessBatch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

func bookOnline(t *testing.T, e *testutil.Env, h *testutil.Hotel, token, key string) testutil.Resp {
	t.Helper()
	anon := e.Anon()
	hold := anon.Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": "2026-03-10", "departure": "2026-03-12", "adults": 1,
		"roomLines": []any{map[string]any{"roomTypeId": h.Types["STD"], "quantity": 1}}}).Must(t, 201)
	return anon.Do("POST", "/public/properties/"+h.Slug+"/bookings", map[string]any{"holdToken": hold.Str("holdToken"),
		"primaryGuest": map[string]any{"firstName": "Ada", "lastName": "Lovelace", "email": "ada@example.com"},
		"payment":      map[string]any{"method": "simulated_card", "simulatorToken": token}}, "Idempotency-Key", key)
}

func TestWorkerReconcilesAsyncPaymentAndNotifiesOnce(t *testing.T) {
	e := testutil.NewEnv(t)
	_, h := standardHotel(t, e, "wk")
	bk := bookOnline(t, e, h, "sim_async_approve", "async-booking-1").Must(t, 202)
	if bk.Str("paymentState") != "pending" || bk.Str("statusUrl") == "" {
		t.Fatalf("async payment should be pending: %s", bk.Raw)
	}
	status := e.Anon().Do("GET", bk.Str("statusUrl")[len("/api/v1"):], nil).Must(t, 200)
	if status.Str("status") != "pending" {
		t.Fatalf("public status: %s", status.Raw)
	}
	drain(t, newWorker(e, nil))
	if got := e.QueryInt(`SELECT count(*) FROM payment_operations WHERE status = 'succeeded'`); got != 1 {
		t.Fatalf("worker should complete the capture, got %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); got != 1 {
		t.Fatalf("exactly one payment entry, got %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM notifications WHERE kind IN ('booking.confirmed', 'receipt.issued')`); got != 2 {
		t.Fatalf("expected confirmation and receipt notifications, got %d", got)
	}
	// Redelivery (e.g. a crash after side effects but before ack) must not duplicate anything.
	e.Exec(`UPDATE outbox_events SET status = 'pending', available_at = now() - interval '1 minute'`)
	drain(t, newWorker(e, nil))
	if got := e.QueryInt(`SELECT count(*) FROM notifications`); got != 2 {
		t.Fatalf("redelivery duplicated notifications: %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); got != 1 {
		t.Fatalf("redelivery duplicated payments: %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE status <> 'done'`); got != 0 {
		t.Fatalf("all events should be done, %d left", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM reservations WHERE payment_status = 'paid'`); got != 1 {
		t.Fatalf("the reservation should be paid once the capture settles, got %d", got)
	}
	settled := e.Anon().Do("GET", bk.Str("statusUrl")[len("/api/v1"):], nil).Must(t, 200)
	if settled.Str("status") != "succeeded" {
		t.Fatalf("public status should be succeeded: %s", settled.Raw)
	}
}

func TestWorkerSettlesAsyncDeclineWithoutLosingTheReservation(t *testing.T) {
	e := testutil.NewEnv(t)
	_, h := standardHotel(t, e, "wd")
	bk := bookOnline(t, e, h, "sim_async_decline", "async-decline-1").Must(t, 202)
	if bk.Str("paymentState") != "pending" || bk.Str("bookingReference") == "" {
		t.Fatalf("async decline should start pending with a booking reference: %s", bk.Raw)
	}
	drain(t, newWorker(e, nil))
	settled := e.Anon().Do("GET", bk.Str("statusUrl")[len("/api/v1"):], nil).Must(t, 200)
	if settled.Str("status") != "failed" {
		t.Fatalf("public status should be failed: %s", settled.Raw)
	}
	if got := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); got != 0 {
		t.Fatalf("a declined capture must not post a payment, got %d", got)
	}
	// The reservation stays committed and confirmed; only the payment failed.
	if got := e.QueryInt(`SELECT count(*) FROM reservations WHERE status = 'confirmed' AND payment_status <> 'paid'`); got != 1 {
		t.Fatalf("reservation should remain confirmed and unpaid, got %d", got)
	}
}

type flakyProvider struct {
	billing.Provider
	failures int
}

func (f *flakyProvider) Capture(ctx context.Context, op string, amount int64, cur, token string) (billing.ProviderResult, error) {
	if f.failures > 0 {
		f.failures--
		return billing.ProviderResult{}, billing.ErrProviderUnavailable
	}
	return f.Provider.Capture(ctx, op, amount, cur, token)
}

func TestWorkerRetriesWithBackoffThenDeadLetters(t *testing.T) {
	e := testutil.NewEnv(t)
	_, h := standardHotel(t, e, "retry")
	// sim_timeout: the inline attempt fails, the operation stays pending and the outbox retries.
	bk := bookOnline(t, e, h, "sim_timeout", "timeout-booking-1").Must(t, 202)
	if bk.Str("paymentState") != "pending" {
		t.Fatalf("expected pending: %s", bk.Raw)
	}
	flaky := &flakyProvider{Provider: e.Payments.Provider, failures: 2}
	w := newWorker(e, &billing.Payments{DB: e.DB, Provider: flaky, Clock: e.Clock})
	drain(t, w)
	if got := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE event_type = 'payment.capture_requested' AND status = 'pending' AND attempts = 1 AND available_at > now()`); got != 1 {
		t.Fatal("failed event should be rescheduled with backoff")
	}
	e.Exec(`UPDATE outbox_events SET available_at = now() - interval '1 second' WHERE status = 'pending'`)
	drain(t, w) // second failure
	e.Exec(`UPDATE outbox_events SET available_at = now() - interval '1 second' WHERE status = 'pending'`)
	drain(t, w) // provider recovers; the simulator still honours the original operation id
	if got := e.QueryInt(`SELECT count(*) FROM payment_operations WHERE status = 'succeeded'`); got != 1 {
		t.Fatalf("capture should eventually succeed, got %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); got != 1 {
		t.Fatalf("exactly one payment entry, got %d", got)
	}

	// An event that keeps failing is dead-lettered after max_attempts.
	e.Exec(`INSERT INTO outbox_events (tenant_id, id, event_type, aggregate_type, aggregate_id, max_attempts)
		SELECT tenant_id, gen_random_uuid(), 'mystery.event', 'x', gen_random_uuid(), 3 FROM reservations LIMIT 1`)
	drain(t, w)
	if got := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE event_type = 'mystery.event' AND status = 'dead'`); got != 1 {
		t.Fatal("unknown events must be dead-lettered")
	}
}

func TestWorkerSweepsExpiredHolds(t *testing.T) {
	e := testutil.NewEnv(t)
	_, h := standardHotel(t, e, "sweep")
	e.Anon().Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": "2026-03-10", "departure": "2026-03-12", "adults": 2,
		"roomLines": []any{map[string]any{"roomTypeId": h.Types["STD"], "quantity": 2}}}).Must(t, 201)
	w := newWorker(e, nil)
	if n, err := w.SweepHolds(context.Background()); err != nil || n != 0 {
		t.Fatalf("nothing expired yet: %d %v", n, err)
	}
	e.Clock.Advance(15 * time.Minute)
	if n, err := w.SweepHolds(context.Background()); err != nil || n != 2 {
		t.Fatalf("expected two released allocations: %d %v", n, err)
	}
	if got := e.QueryInt(`SELECT count(*) FROM room_allocations WHERE status = 'held'`); got != 0 {
		t.Fatalf("held allocations remain: %d", got)
	}
}
