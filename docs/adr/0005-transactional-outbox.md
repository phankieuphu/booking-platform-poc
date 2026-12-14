# ADR 0005: Transactional outbox with idempotent workers

## Status

Accepted (POC).

## Context

Some business changes trigger side effects: confirmation and cancellation notifications, receipts, low-stock
alerts, and payment captures and refunds that need a provider call. Performing those side effects inside the
request transaction risks either losing them (crash after commit) or sending them for changes that roll back.
A message broker would add infrastructure and still need dual-write handling.

## Decision

- `outbox.Enqueue(ctx, tx, ...)` inserts into `outbox_events` **in the same transaction** as the business
  change. The event types are `booking.confirmed`, `reservation.cancelled`, `payment.capture_requested`,
  `payment.refund_requested`, `receipt.issued`, and `stock.low`.
- The worker (`internal/worker`) polls every `WORKER_POLL_INTERVAL` (default 1 s) and claims batches
  (default 20) through `app_claim_outbox_events`. That SECURITY DEFINER function uses
  `FOR UPDATE SKIP LOCKED`, sets `status = 'processing'`, increments `attempts`, and sets a lease in
  `locked_until`. Events whose lease expires are reclaimed.
- Each event is processed in **its own tenant's scope** (`db.InTenant`), so RLS applies exactly as in the
  API.
- **Handler idempotency:**
  - Notification handlers insert `(event_id, handler)` into `processed_events` with
    `ON CONFLICT DO NOTHING`. They run the side effect only when that row was newly inserted, and they mark
    the event `done` in the same transaction. `notifications` also has `UNIQUE (event_id, kind)`.
  - Payment handlers call `Payments.Process`. It is safe to run repeatedly and concurrently, because the
    provider call is keyed by `provider_operation_id` and posting happens once under the operation row lock
    ([ADR 0006](0006-payments-idempotency-and-ledger.md)).
- **Retries:** exponential backoff of `2^attempts` seconds, capped at 5 min. After `max_attempts` (default
  8), or for an unknown event type, the event is marked `dead`. `/readyz` exposes pending and dead counts
  and the oldest pending timestamp (`app_outbox_backlog`).
- The worker also sweeps expired holds every 30 s, one transaction per tenant.

## Alternatives considered

- **Message broker (SQS, Kafka).** Still needs an outbox to avoid dual writes, and adds infrastructure.
  The outbox could later feed a broker.
- **LISTEN/NOTIFY.** Lower latency, but not durable on its own. It could be added as a wake-up hint.
- **Synchronous side effects in the request.** Not atomic. Rejected. Payment capture is still attempted
  inline for good UX, but the outbox is the guarantee.

## Consequences

- Side effects are at-least-once, and effects are exactly-once per handler.
- Latency is bounded by the poll interval.
- Polling cost is constant. The partial index `outbox_events_pending_idx` keeps claims cheap. Done rows
  accumulate and need a retention job later.
- Dead events need operator attention. Alert on `dead > 0` ([scaling](../scaling.md)).
