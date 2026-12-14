# ADR 0006: Payments: idempotency keys with request fingerprints, a replaceable simulated provider, immutable financial entries, and separate booking and payment lifecycles

## Status

Accepted (POC).

## Context

Payment requests are retried by browsers, proxies, and workers, and a retry must never charge or post
twice. The POC has no real gateway, but the design should accept one later without touching booking code.
Financial history must be auditable. Card failures should not destroy a valid reservation, and
cancellations should not silently move money.

## Decision

1. **Idempotency-Key** (`internal/platform/idempotency`). The header is required on
   `POST /public/properties/{slug}/bookings`, `POST /properties/{id}/folios/{folioId}/payments`, and
   `POST /properties/{id}/payments/{paymentId}/refunds`. It must be 8 to 200 characters of
   `[A-Za-z0-9._:-]`.
   - Fingerprint: SHA-256 over the canonical JSON of the property ID, the path IDs, and the validated
     request body.
   - `Begin` inserts a placeholder into `idempotency_records`, unique on `(tenant_id, scope, key)`, in the
     **same transaction** as the operation. A concurrent duplicate blocks on the unique index until the
     first transaction commits and then replays the stored result. The same key with a different
     fingerprint gets `409 IDEMPOTENCY_KEY_REUSED`.
   - `Complete` stores the status and resource ID before commit.
2. **Provider port** (`billing.Provider` with `Capture` and `Refund`). Implementations must be idempotent on
   `operationID`. The platform sends the stable `provider_operation_id` (`op_<uuid>`) on every retry.
   `Simulator` is the POC implementation, backed by `simulator_operations`, with tokens `sim_approve`,
   `sim_decline`, `sim_async_approve` (processing first, succeeds on a later call), `sim_async_decline`
   (processing first, declines on a later call), and `sim_timeout` (transient error first). A real gateway replaces `Simulator` in `cmd/api` and `cmd/worker` wiring only.
3. **Provider calls happen outside database transactions.** `Payments.Process` reads the operation, calls
   the provider, then opens a new transaction. In that transaction it locks the operation row
   `FOR UPDATE`, returns if the operation is no longer `pending`, locks the folio, sets
   `succeeded` or `failed`, and posts.
4. **Immutable ledger.** `folio_entries` is INSERT-only for the runtime role. Corrections are `credit`
   entries with a `credit_kind` that reference the charge they offset. Payments and refunds post exactly once
   (`UNIQUE payment_operation_id`). Refunds lock the original capture and cap pending plus succeeded refunds
   at the captured amount (`REFUND_EXCEEDS_CAPTURED`). Receipts and invoices are numbered per property under
   a row lock (`document_sequences`).
5. **Lifecycle separation.** `reservations.status` (booking lifecycle) and `payment_operations.status`
   (payment lifecycle) are independent. `reservations.payment_status` is derived from folio totals. A
   declined card leaves the reservation `confirmed` and `unpaid`. Cancellation and no-show post credits, and
   refunds are always a separate, explicitly requested operation (`billing.refund` permission).
6. Manual tenders (`cash`, `card_terminal`, `bank_transfer`) succeed and post in the request transaction
   (201). `simulated_online` returns 202 with a `statusUrl` while pending, and the outbox drives completion
   ([ADR 0005](0005-transactional-outbox.md)).

## Alternatives considered

- **Idempotency in Redis.** Not atomic with the operation and lost on failover. Rejected.
- **Key without fingerprint.** It would silently replay a different request. Rejected.
- **Mutable balance columns or editable entries.** Simpler queries, but no audit trail. Rejected.
- **Cancelling the reservation on payment failure.** It would surprise guests and staff, and pay-at-property
  is a legitimate state. Rejected.

## Consequences

- Retries are safe end to end: client to API, API to provider, and worker to provider.
- Folio balances and reservation payment status are computed rather than stored as truth, and they can be
  recomputed at any time.
- `idempotency_records` grows without bound and needs a TTL purge later.
- A real gateway also needs webhook handling and reconciliation. The port and operation table are the
  place for it.
