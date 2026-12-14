# Concurrency evidence

This page records measured results for the four POC invariants under contention: a room is never
sold twice, finite inventory is never oversold, stock never goes negative, and a replayed payment
posts once. The measurement is `TestConcurrencyEvidence` in
`backend/internal/integration/concurrency_evidence_test.go`. It is opt-in and asserts every
invariant before it records a row, so a run that writes this table has passed every invariant check.

## How to reproduce

```bash
cd backend
CONCURRENCY_EVIDENCE=1 TEST_REQUIRE_DB=1 \
TEST_DATABASE_ADMIN_URL='postgres:///postgres?host=/tmp&sslmode=disable' \
TEST_REDIS_URL=redis://127.0.0.1:6379/0 \
CONCURRENCY_REPORT=/tmp/concurrency.md \
go test ./internal/integration -run TestConcurrencyEvidence -count=1 -v
```

Each run uses a freshly migrated database. The API runs as the `hotel_app` runtime role (RLS
enforced, no `BYPASSRLS`), so these numbers include RLS and tenant-context overhead.

## Test environment

| Item | Value |
|---|---|
| Host | Apple M5, 10 cores, 24 GiB RAM, macOS (darwin/arm64) |
| Go | go1.27.3, `GOMAXPROCS=10` |
| PostgreSQL | 18.7 (Homebrew), local Unix socket, default configuration |
| Redis | 7 (Docker `redis:7-alpine`), cache enabled |
| API | In-process `httptest` server running the real router, middleware, and pgx pool. Load is generated in the same process |
| Data size | Each scenario uses its own tenant and property: one room, ten rooms, one material, and one folio |

## Results (2026-12-14)

| Scenario | Workers | Requests | 2xx | 409 | Invariant check | p50 ms | p95 ms | p99 ms | req/s |
|---|---|---|---|---|---|---|---|---|---|
| Last room: holds on 1 room | 100 | 100 | 1 | 99 | 1 winner, 1 blocking allocation | 37.1 | 43.3 | 43.9 | 2257 |
| 10 rooms: holds | 50 | 200 | 10 | 190 | 10 winners, 0 overlapping allocations | 17.6 | 60.0 | 63.7 | 1839 |
| Stock: deduct 3 from 100 | 100 | 100 | 33 | 67 | 33 succeed, balance 1 = ledger sum, never negative | 192.2 | 213.7 | 215.1 | 462 |
| Payment replay: same key | 100 | 100 | 100 | 0 | 1 operation, 1 financial entry | 48.6 | 55.9 | 56.4 | 1742 |
| Availability search (read) | 25 | 1000 | 1000 | 0 | n/a | 5.4 | 13.5 | 17.2 | 3901 |

The 409s are the expected losing outcomes: `INVENTORY_UNAVAILABLE` for holds and
`INSUFFICIENT_STOCK` for deductions. No request returned any other status. The invariant checks
query committed rows directly:

- **Holds.** Exactly one active allocation exists for the single room. No two blocking allocations
  overlap for the ten-room type, which the PostgreSQL exclusion constraint also enforces.
- **Stock.** 33 deductions of 3 succeeded against 100 units. The balance row (1) equals the signed
  sum of the movement ledger (1).
- **Payments.** Every one of the 100 replays returned the same payment. One payment operation and one
  folio entry exist.

## Interpretation and limits

- Stock deductions serialise on a single balance row (`SELECT … FOR UPDATE`), so latency grows with
  the queue length. About 2 ms per locked transaction is the expected cost of correctness for
  one hot row. Distinct materials or locations do not contend.
- These figures come from one developer machine with the load generator in the same process. They
  show that the invariants hold and give an order of magnitude only. They are **not** capacity
  figures for AWS. The POC sets no numeric latency or throughput targets, and those remain open.
  Before production, repeat the measurement against the staging stack (Fargate tasks and RDS)
  using an external load generator.
- The regular test suite has smaller always-on versions of these checks: 12 parallel holds, 10
  stock deductions, and 20 payment replays.
