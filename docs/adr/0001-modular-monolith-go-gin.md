# ADR 0001: Modular monolith in Go/Gin with separate api and worker processes

## Status

Accepted (POC).

## Context

The POC has to show multi-tenant hotel operations end to end: property setup, inventory, public booking,
stays, billing, materials, and reporting. These areas are tightly coupled at the data level. A booking
confirmation, for example, writes the reservation, room allocations, nightly price snapshots, a folio with
room charges, and an outbox event, and all of it must commit atomically. The team is small, and the
deployment target ([ADR 0009](0009-aws-ecs-fargate-topology.md)) should stay simple. Some work, such as
payment reconciliation, notifications, and hold expiry, must happen outside the request path.

## Decision

- Build one Go module (`backend/`) on Gin, organized as a **modular monolith**. `internal/modules/` holds
  `access`, `property`, `booking`, `billing`, `materials`, and `reporting`. Each module registers its own
  routes on shared router groups (`internal/server/server.go`: `public`, `anySession`, `staff`, `platform`,
  `prop`).
- Cross-cutting concerns go in `internal/platform/*`: db, cache, idempotency, httpx, money, dates, ids,
  audit, migrate, and logging. Authentication goes in `internal/auth`, and the transactional outbox in
  `internal/outbox`.
- Modules call each other through Go functions that take the caller's `pgx.Tx`. For example, `booking`
  calls `billing.CreateFolio`, `billing.PostNightCharges`, `billing.CreditNights`, and
  `Payments.RequestCapture`. Cross-module invariants therefore commit in one PostgreSQL transaction.
- Build four binaries from one image (`backend/Dockerfile`, `cmd/`):
  - `api`: HTTP on `:8080`, `/api/v1`, `/healthz`, `/readyz`, and the OpenAPI document and docs.
  - `worker`: polls the outbox, reconciles payments, and sweeps expired holds every 30 s. It has no HTTP
    listener.
  - `migrate`: `up`, `down`, and `status`, run as the schema owner.
  - `seed`: repeatable demo data, which it creates by calling the real API handler in-process.
- `api/openapi.yaml` is the contract. The web app checks for drift against it (`npm run check:api`).

## Alternatives considered

- **Microservices per module.** The modules would get independent deploys, but every confirmation would
  need distributed transactions or sagas, and the POC would carry far more infrastructure and failure
  modes. Rejected for now.
- **A single process with background goroutines.** Simpler, but request load and background load could not
  scale or fail independently, and web tasks would need extra privileges to run jobs. Rejected.
- **Other web frameworks or languages.** Gin is small and well known, and Go suits a long-running worker
  and a static binary. No strong reason to choose otherwise.

## Consequences

- Atomic cross-module changes, with one database, one migration stream, and one deployable image.
- Module boundaries are enforced only by convention and package structure, not by the network. Keeping
  cross-module calls narrow (functions that take `pgx.Tx`) leaves a later extraction possible.
- The api and worker scale independently, and the worker can run with no ingress.
- Every handler runs inside `db.InTenant`, so tenant isolation is the same in both processes
  ([ADR 0002](0002-postgresql-rls-tenant-isolation.md)).
