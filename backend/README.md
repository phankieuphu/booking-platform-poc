# Backend (Go / Gin modular monolith)

Commands (`cmd/`): `api` (HTTP, `/api/v1`, `/healthz`, `/readyz`, `/api/v1/docs`), `worker` (outbox delivery,
payment reconciliation, hold sweep), `migrate up|down [n]|status`, and `seed` (repeatable demo data).
Modules (`internal/modules/`): access, property, booking, billing, materials, reporting. Contract: `../api/openapi.yaml`.

## Run

```sh
docker compose up --build            # from the repo root: postgres, redis, migrate, seed, api, worker, web
# POSTGRES_HOST_PORT / API_HOST_PORT override host ports if 5432/8080 are taken
```

Seeded logins (password `Password123!`): `admin@platform.local` (platform, `scope: "platform"`),
`owner@harbor.test`, `manager@harbor.test`, `frontdesk@harbor.test`, `housekeeping@harbor.test`,
`accounts@harbor.test`, `owner@alpine.test`, `owner@sakura.test`, …

## Test

```sh
go test ./... -count=1                                   # needs a local PostgreSQL superuser
TEST_DATABASE_ADMIN_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable \
TEST_REDIS_URL=redis://localhost:6379/0 go test ./... -count=1
```

Each integration test creates its own database, migrates it as `hotel_migrator`, and talks to it as the
non-owner `hotel_app` (NOBYPASSRLS) and `hotel_platform` roles.

## Invariants and how they are enforced

| Invariant | Mechanism |
|---|---|
| Tenant/property isolation | Default-deny RLS on every tenant table keyed by transaction-local `app.tenant_id`; composite tenant/property foreign keys; server-side permission + assignment checks (404 outside scope, 403 inside) |
| A room is never sold twice | Candidate rooms locked `FOR UPDATE` in id order; expired holds released in the same transaction; `EXCLUDE USING gist (room_id WITH =, stay WITH &&)` on live allocations |
| Stock never negative | Balance rows locked in stable order; `CHECK (quantity >= 0)`; append-only movements |
| Payments post once | `Idempotency-Key` stored with fingerprint in the same transaction; stable provider operation id; operation row lock; unique `folio_entries.payment_operation_id`; refunds capped under the payment row lock |

## Provisional POC decisions (ADR-lite)

- Holds: property `holdDurationMinutes` (default 10). Online same-day bookings close at the property-local `arrivalCutoffTime`.
- Physical rooms are assigned at hold time; customers choose room types.
- Room charges are posted per night at confirmation (business date = stay night). Cancellation credits all
  nights; no-show (after the local `noShowCutoffTime` on arrival day) keeps the first night; early check-out credits remaining nights.
  Refunds are always a separate billing operation.
- Date changes keep the confirmed price of overlapping nights unless `reprice: true`; superseded snapshots are retained.
- Tax is a per-property basis-point rate (default 0) stored separately; one currency per property; invoice and
  receipt numbers are sequential per property.
- Reports: lodging revenue = room charges − room credits (incl. discounts) by business date; ADR / RevPAR use occupied /
  sellable room nights (blocks excluded); null when the denominator is 0; report `to` is inclusive.
- Date ranges elsewhere (stays, blocks, seasonal rules, calendar) are half-open: `endDate` is exclusive.
- Redis only caches availability, mirrors holds, and backs rate limits; a circuit breaker bypasses it on failure.
