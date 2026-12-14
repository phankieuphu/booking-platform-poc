# ADR 0003: Provisional physical room assignment at hold time, guarded by an exclusion constraint

## Status

Accepted (POC).

## Context

Guests book room types, but a room can only be sold once per night. Counting available rooms per type
(type-level inventory) is cheap, but date changes, transfers, blocks, and partial-stay moves can leave a
set of bookings where every night has capacity in aggregate and yet no single room is free for a whole stay.
Concurrent checkouts must not oversell, and the database should be the final arbiter.

## Decision

- At **hold time** (`POST /public/properties/{slug}/holds`), `AllocateRooms` (`booking/inventory.go`)
  assigns a concrete physical room to every requested line. Staff bookings do the same at creation.
- The procedure, inside one tenant transaction:
  1. `ExpireHolds` releases expired holds for the property.
  2. Lock every candidate room of the requested types with `SELECT ... FOR UPDATE ORDER BY id`. The
     consistent order prevents deadlocks.
  3. Select rooms that are active, have no overlapping allocation in `held`, `confirmed`, or `in_house`,
     and have no overlapping active `room_blocks`.
  4. Insert `room_allocations` rows with `status = 'held'`, the `hold_id`, and `stay = [arrival, departure)`.
- `room_allocations_no_double_booking EXCLUDE USING gist (room_id WITH =, stay WITH &&) WHERE status IN
  ('held','confirmed','in_house')` is the final guarantee. `room_blocks_no_overlap` does the same for blocks.
- Checkout converts the held rows to `confirmed`. It requires exactly one updated row per line; otherwise
  it returns `HOLD_EXPIRED`. Check-in moves rows to `in_house`, and check-out to `completed`, trimming the
  range on early departure. A transfer ends one segment and opens another, so one reservation line can
  have several allocation segments.
- Explicit and preferred rooms (staff assignment, date changes) are satisfied before automatic picks.

## Alternatives considered

- **Type-level counters with room assignment at check-in.** Faster, and it allows more overbooking
  flexibility, but it cannot guarantee a single room for the whole stay and pushes conflicts to the front
  desk. Rejected for the POC.
- **Optimistic insert relying only on the exclusion constraint.** It is correct, but under contention it
  returns many 23P01 errors. Locking candidate rooms first serializes competing writers cleanly, and the
  constraint remains a backstop.
- **Redis-based locks.** Not authoritative ([ADR 0004](0004-redis-cache-only.md)). Rejected.

## Consequences

- No double booking, even under concurrent requests or application bugs.
- Short holds (10 min by default) tie up specific rooms, and abandoned carts reduce availability until
  they expire. Checkout, hold creation, and the worker sweep all release expired holds.
- Writers for the same room types at one property serialize. That is acceptable at hotel scale; see
  [scaling](../scaling.md).
- Customers cannot pick a room number online. Staff can reassign at check-in or by transfer.
