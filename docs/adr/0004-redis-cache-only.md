# ADR 0004: Redis is a cache and hold mirror only; PostgreSQL is authoritative

## Status

Accepted (POC).

## Context

Public availability searches are read-heavy, and lookup and login endpoints need rate limits that hold
across API replicas. Using Redis for holds or locks would be faster, but any state that exists only in
Redis can be lost on failover. Lost hold state could release inventory incorrectly or confirm a booking
twice.

## Decision

`internal/platform/cache` uses Redis only for disposable data:

- **Availability read models** for public searches, namespaced by a per-property generation counter
  (`ver:avail:<propertyId>`). Holds, bookings, and the hold sweep `Bump` the counter, and entries also
  expire by TTL.
- **Hold mirror** (`hold:<id>` with a TTL until expiry). Informational only, for dashboards.
- **Fixed-window rate limits** (`rl:*`) for reservation lookup, login, and business registration.

Every method degrades safely:

- With no `REDIS_URL`, Redis features are off.
- On error, a 5 s circuit breaker bypasses Redis. Rate limiting falls back to an in-process window.
- `/readyz` reports Redis as `disabled` or `degraded` but never fails readiness because of it.
- Short client timeouts (500 ms dial, 300 ms read and write) and `MaxRetries = 0`.

Holds, allocations, and expiry are stored and enforced in PostgreSQL only. Checkout always revalidates the
hold row under `FOR UPDATE`.

## Alternatives considered

- **Holds in Redis with TTL.** Fast expiry, but lost on failover and impossible to make atomic with the
  reservation insert. Rejected.
- **No cache.** Simpler, but every search hits PostgreSQL. Acceptable for the POC, but the cache is cheap
  to keep, given that it is optional.
- **Redis-backed distributed locks for inventory.** Duplicates guarantees the database already provides
  ([ADR 0003](0003-physical-room-assignment-at-hold.md)). Rejected.

## Consequences

- A Redis outage cannot release inventory, confirm bookings, or corrupt data. Searches just get slower.
- A missed `Bump` during an outage can serve stale availability until the TTL expires. This is harmless,
  because holds revalidate against PostgreSQL.
- During a Redis outage, rate limits are per replica, so the effective limit is roughly multiplied by the
  replica count.
