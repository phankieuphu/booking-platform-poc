# Scaling and trade-offs

The POC is designed for correctness first. This document explains how each tier scales, where contention
lives, and which trade-offs were accepted.

## Stateless tiers

- **api.** Stateless: sessions, idempotency, and holds live in PostgreSQL. Scale horizontally behind the ALB.
  Terraform provides CPU target-tracking autoscaling for api and web (prod: 2 to 6 tasks at 60% CPU). The HTTP server timeouts are 10 s read-header and 30 s read and write, with a
  15 s graceful shutdown.
- **web.** A stateless Next.js standalone server. Scale horizontally.
- **worker.** Several replicas are safe. `app_claim_outbox_events` uses `FOR UPDATE SKIP LOCKED` with a
  lease, and handlers are idempotent ([ADR 0005](adr/0005-transactional-outbox.md)). Scale on outbox
  backlog (`/readyz` reports `pending` and `oldestPendingAt`). The hold sweep runs in every replica. It is
  idempotent, but redundant across replicas.

## PostgreSQL, the bottleneck by design

PostgreSQL is authoritative for inventory, money, and stock, so write throughput is bounded by the primary.

| Hot path | Contention scope | Mechanism | Trade-off |
|---|---|---|---|
| Hold and staff booking | Rooms of the requested types **at one property** | `SELECT ... FOR UPDATE ORDER BY id` and the exclusion constraint | Concurrent checkouts for the same room types queue briefly. This is fine at single-hotel volumes, and properties never contend with each other. |
| Payment posting | One folio, one operation | Row locks on the folio and operation | Negligible. |
| Invoice and receipt numbers | One property | `document_sequences` row lock until commit | Gapless numbering serializes issuance per property. |
| Stock movement | One material at one property | Advisory lock plus balance row locks | Movements of the same SKU serialize. Different SKUs run in parallel. |
| Outbox claim | Global table | `SKIP LOCKED` and a partial index | Scales with workers. Add retention for `done` rows. |

- Connection settings: `statement_timeout = 15s` and `lock_timeout = 10s` bound lock waits. Transactions retry
  serialization failures and deadlocks up to 3 times. Keep the pool size times the task count below the
  RDS `max_connections`, or add RDS Proxy or PgBouncer in transaction mode. That is compatible with RLS,
  because the tenant context is set per transaction rather than per session.
- Indexes lead with `tenant_id` or `property_id`. GiST indexes back the range and overlap queries on
  `room_allocations`, `room_blocks`, and `seasonal_rules`.
- **Read scaling:** reports and dashboards are computed live from source rows (`reporting.loadDays`, at most
  366 days). That is fine for one property-year. For portfolio-wide analytics, move to a read replica or
  nightly materialized aggregates, accepting some staleness.
- **Vertical first, then partition.** All tables carry `tenant_id`, so large tenants can later move to
  dedicated databases (shard by tenant) without schema changes. RLS would remain the in-database guard.

## Redis

Redis is optional and only accelerates reads ([ADR 0004](adr/0004-redis-cache-only.md)). The availability
cache is keyed by a per-property version, so a write invalidates one property's cache. Losing Redis costs
latency, not correctness. One caveat: rate limits become per-replica while Redis is down.

## Asynchronous work

Payment capture is attempted inline and reconciled by the worker, so provider latency does not hold database
locks: the provider call happens outside transactions. Notification delivery latency is bounded by the poll
interval (1 s default) plus backoff on failure (exponential, capped at 5 min, 8 attempts, then `dead`).
Alert when `dead > 0` or when `oldestPendingAt` grows. The CloudWatch alarms `outbox-backlog` and
`outbox-dead` exist in `infra/terraform/modules/observability`, but they stay inactive until the worker
publishes `OutboxPending` and `OutboxDead` metrics.

## Cost-oriented trade-offs

- **Modular monolith** ([ADR 0001](adr/0001-modular-monolith-go-gin.md)): one image and one database, with
  no distributed transactions. If one module (for example availability search) needs independent scale,
  extract it behind the same functions.
- **Fargate compared with a single EC2 instance** ([ADR 0009](adr/0009-aws-ecs-fargate-topology.md)):
  Fargate buys multi-AZ availability and per-service scaling. A single EC2 instance running Compose is
  cheapest for pilots, but it is a single point of failure.
- **Physical assignment at hold time** ([ADR 0003](adr/0003-physical-room-assignment-at-hold.md)) is stronger
  than counter-based inventory, but serializes writers per room type and ties rooms to abandoned carts for
  up to `hold_minutes`.

## Known limits and next steps

1. Fix client IP resolution behind the ALB (`SetTrustedProxies`) so per-IP limits work at scale.
2. Add retention for `outbox_events` (done), `idempotency_records`, `sessions`, and `notifications`.
3. Use a single leader, or an advisory lock, for the hold sweep when running many workers.
4. Use a read replica for reporting, and RDS Proxy for connection fan-out.
5. Load-test checkout for one property and room type to size API tasks and pools.
