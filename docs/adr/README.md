# Architecture decision records

These ADRs follow Michael Nygard's format: Status, Context, Decision, Alternatives considered, and
Consequences. To add one, copy the structure, use the next number, and link it here. Superseded ADRs stay in
place with their status updated.

| # | Title | Status |
|---|---|---|
| [0001](0001-modular-monolith-go-gin.md) | Modular monolith in Go/Gin with separate api and worker processes | Accepted |
| [0002](0002-postgresql-rls-tenant-isolation.md) | PostgreSQL RLS, tenant-aware composite FKs, separate runtime, platform, and migrator roles | Accepted |
| [0003](0003-physical-room-assignment-at-hold.md) | Provisional physical room assignment at hold time with an exclusion constraint | Accepted |
| [0004](0004-redis-cache-only.md) | Redis is a cache and hold mirror only; PostgreSQL is authoritative | Accepted |
| [0005](0005-transactional-outbox.md) | Transactional outbox with idempotent workers | Accepted |
| [0006](0006-payments-idempotency-and-ledger.md) | Payments: idempotency keys with fingerprints, replaceable simulated provider, immutable entries, lifecycle separation | Accepted |
| [0007](0007-poc-policy-defaults.md) | POC policy defaults: holds, numbering, tax, reporting definitions, guest lookup and profiles | Accepted |
| [0008](0008-single-nextjs-app-three-route-groups.md) | A single Next.js app with three route groups | Accepted |
| [0009](0009-aws-ecs-fargate-topology.md) | AWS ECS Fargate topology compared with a single-EC2 lower-cost alternative | Proposed |
| [0010](0010-versioned-operating-policies.md) | Versioned, property-scoped operating policies pinned at quote time, behind per-property activation | Accepted (rules pending sign-off) |

See also: [architecture diagrams](../architecture/diagrams.md), [data dictionary](../data-dictionary.md),
[security](../security.md), [scaling](../scaling.md), [user guide](../user-guide.md).
