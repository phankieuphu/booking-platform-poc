# ADR 0007: POC policy defaults

## Status

Accepted (POC). These defaults are the **legacy baseline** of the versioned policy engine (ADR 0010); each
property keeps them until approved rules are published and activated. Each item is provisional and expected to become tenant- or property-configurable as
product requirements firm up.

## Context

Several business rules had no confirmed requirements during the POC. The system still needs consistent,
testable behavior, so these defaults are recorded here in one place.

## Decision

| Area | Default | Where |
|---|---|---|
| Hold duration | `properties.hold_minutes`, default **10**, allowed range 1 to 60. The expiry is `created_at + hold_minutes`. | migration 0003, `booking/public.go` |
| Same-day online booking | Closes at the property-local `arrival_cutoff_time` (default 22:00). | `createHold` |
| Booking window | At most 30 nights, 10 rooms per booking, and arrival up to 550 days ahead. | `booking/reservation.go` constants |
| Deposit | The `deposit` payment option captures 30% of the grand total (`depositBps = 3000`). | `booking/public.go` |
| Room charges | Posted per night at confirmation, with the business date set to the stay night. | `billing.PostNightCharges` |
| Cancellation | Allowed only while `confirmed`. Credits all nights and does not refund automatically. | `booking/commands.go` |
| No-show | Allowed after the property-local `no_show_cutoff_time` (default 23:00) on the arrival day. The first night is kept, and later nights are credited. | `CheckNoShow`, `noShow` |
| Early check-out | Credits the remaining nights. A same-day departure still occupies the first night. | `checkOut` |
| Date changes | Overlapping nights keep their confirmed price unless `reprice: true`. Superseded snapshots are kept. | `changeDates`, `nightly_prices` |
| Invoice and receipt numbering | Sequential and gapless **per property**: `INV-000001`, `RCT-000001`. | `document_sequences`, `NextDocumentNumber` |
| Tax | `properties.tax_rate_bps`, **default 0** (zero tax), stored separately per night (`nightly_prices.tax_minor`) and posted as `tax` category entries. Seeded demo properties set non-zero rates to exercise the path. | migration 0003, pricing |
| Currency | One currency per property. Money is integer minor units. | `properties.currency` |
| Lodging revenue | Room-category charges minus room-category credits (including discounts), by `business_date`. | `reporting.loadDays` |
| Occupied room night | A night covered by an allocation in status `in_house` or `completed`, which means the guest checked in. Confirmed-but-not-arrived, cancelled, and no-show stays are not occupied. | `reporting.loadDays` |
| Sellable room night | Active rooms minus rooms with any active block (`maintenance` or `out_of_service`) on that night. | `reporting.loadDays` |
| ADR | Lodging revenue divided by occupied room nights, rounded half away from zero. **Null** when the denominator is 0. | `reporting.ADR` |
| RevPAR | Lodging revenue divided by sellable room nights, rounded the same way. **Null** when the denominator is 0. | `reporting.RevPAR` |
| Occupancy | Occupied divided by sellable, rounded to 4 decimals. Null when nothing was sellable. | `reporting.Occupancy` |
| Report range | `to` is inclusive, at most 366 days. Weekly buckets are ISO weeks. Money fields require `reports.financial`. | `reporting` |
| Guest lookup | `POST /public/reservation-lookup` needs the **booking reference and the primary guest's email**. Mismatches and unknown references both return 404. The endpoint is rate-limited per IP (default 10 per minute). The response is a bounded view, with the guest shown as first name and last initial. | `booking/public.go` `lookup` |
| Public guest profiles | Public checkout **always creates a new guest profile** (`matchNone`) and never matches, updates, or links an existing one, because email ownership is not verified. Staff flows may reuse a profile that is already visible to the acting property (`matchVisible`). | `booking/reservation.go` `upsertGuest` |

## Alternatives considered

- **Configurable cancellation and no-show policies per rate plan.** This is the right long-term model, but
  it was deferred until requirements exist.
- **Counting `confirmed` allocations as occupied (on-the-books occupancy).** Useful for forecasting, but it
  inflates historical ADR. A forecast report could expose it separately.
- **Merging public bookings into existing profiles by email.** Better deduplication, but anyone could then
  attach bookings to, or read details from, another person's profile. Rejected until email verification
  exists. Staff can merge manually later.

## Consequences

- Behavior is predictable and covered by tests (`stay_test.go`, `metrics_test.go`, `pricing_test.go`).
- Guest profiles will contain duplicates from repeated public bookings. A verified-email or staff merge
  flow is future work.
- Changing a default later must consider existing data. For example, renumbering invoices is not allowed.
