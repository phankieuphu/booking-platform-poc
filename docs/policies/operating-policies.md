# Configurable hotel operating policies: decision record and acceptance examples

Backlog item 1 (P1). This record tracks the operator decisions for tax, invoice numbering, cancellation,
no-show, reporting, and staff permissions. It also lists the worked examples that sign-off must reconcile
against, and it records what the system does until each area is approved.

**Rule of this document:** an area's behavior changes only after its row in the
[sign-off register](#sign-off-register) is marked **Approved**, with a named approver, an effective date,
and the worked examples reconciled. Until then the **legacy baseline** stays active. The legacy baseline
is the POC behavior recorded in [ADR 0007](../adr/0007-poc-policy-defaults.md).

## Sign-off register

| Area | Owner (role) | Approver | Status | Effective | Notes |
|---|---|---|---|---|---|
| Tax basis, inclusive/exclusive, exemptions, rounding | Finance | _pending_ | **Pending** | n/a | First launch jurisdiction needs finance sign-off before activation. |
| Invoice numbering (scope, start, reset, existing sequences) | Finance | _pending_ | **Pending** | n/a | Existing per-property sequences always continue (see I-1). |
| Invoice corrections | Finance | _pending_ | **Pending** | n/a | Today: folio credits plus a newly numbered invoice. Credit notes are not built. |
| Cancellation (cutoff, fee, overrides, inventory release) | Hotel operations | _pending_ | **Pending** | n/a | |
| No-show (cutoff, fee, deposit handling) | Hotel operations | _pending_ | **Pending** | n/a | |
| Reporting (lodging revenue, date basis, ADR/RevPAR, no-shows) | Finance + tenant owner | _pending_ | **Pending** | n/a | The `stay_night` basis is available as a labeled preview only. |
| Permission matrix | Tenant owner | _pending_ | **Pending** | n/a | Provisional grants are listed under Permissions below. |
| New automation (for example, automatic no-show) | Hotel operations | _pending_ | **Not requested** | n/a | Any automation must use the guarded staff command path. |

Record each approval as: the approved rule, its scope (tenant or property), the effective date
(property-local), the approver, and the worked examples it was reconciled against. A sign-off reference
can be stored with a publication (`signOffReference`) so that the policy history links to this register.

## What is built while decisions are pending

The engine, versioning, and audit trail ship now. Changed rules stay inactive by default.

- Every property has an immutable **legacy policy version** (`isLegacy: true`). It reproduces POC behavior
  exactly. It reads the live property settings (`taxRateBps`, `noShowCutoffTime`), as POC code always did.
  It retains the first night on no-show, charges no cancellation fee, and numbers invoices `INV-000001`.
- Staff with `policies.write` can draft and preview new versions. Staff with `policies.publish` can
  publish a version with an effective date and a reason. Publication can happen before activation, so
  approved rules can be staged.
- **Per-property activation** (`PUT /policies/activation`) is off by default. While it is off, quotes and
  new bookings use the legacy version, even if non-legacy versions are published. Turning activation off
  again affects only new transactions. Existing holds and reservations keep the version pinned at quote time.
- Holds pin the version in effect when the quote is created. A booking inherits the hold's version and
  stores the guest-visible terms (`agreedTerms`). Cancellation, no-show, and repricing use the pinned
  version, even after a newer publication.

## Rules engine capabilities (available once approved)

| Area | Supported rule | Not built (needs a decision first) |
|---|---|---|
| Tax | One rate in basis points. `exclusive` (tax added) or `inclusive` (tax extracted from the price). Calculated per night and rounded half away from zero in minor units. | Exemptions, multiple or compound taxes, tax on fees, per-line rounding alternatives |
| Invoice numbering | Per-property sequence that never resets. Configurable `prefix` and `minDigits`. Existing sequences continue. | Yearly resets, tenant-wide sequences, custom start values above the current sequence |
| Cancellation | An optional cutoff (`daysBeforeArrival` + property-local `localTime`). Separate fees before and after the cutoff. | Rate-plan-specific policies, partial-room cancellation |
| No-show | Earliest property-local time on the arrival date, plus a fee | Automatic no-show marking |
| Fees | `none`, `first_night` (retain the first night's room and tax charges on every room), `percent_of_room_total` (bps of room charges net of discount), `fixed` (amountMinor per booking) | Tax on fees, fees per room for `fixed` |
| Overrides | With `reservations.policy_override` and a reason, staff can reduce or waive a charge-based fee, waive a retained night, or record a no-show before the cutoff. | Increasing a fee above the policy amount |

Fees post at most once per reservation and event. `reservation_fee_assessments` is unique on
(reservation, kind) and is written in the same transaction as the state transition. Refunds of
deposits remain a separate, idempotent billing operation.

## Permissions (provisional matrix, pending tenant-owner approval)

| Action | Permission | Scope | Owner | Manager | Receptionist | Accountant | Housekeeping |
|---|---|---|---|---|---|---|---|
| View policies and history | `policies.read` | Property assignment | ✓ | ✓ | ✓ | ✓ | |
| View a cancellation/no-show assessment | `reservations.read` (unchanged) | Property assignment | ✓ | ✓ | ✓ | ✓ | ✓ |
| Edit and preview drafts | `policies.write` | Property assignment | ✓ | ✓ | | | |
| Publish, toggle activation | `policies.publish` | Property assignment | ✓ | | | | |
| Override fee or cutoff (with reason) | `reservations.policy_override` | Property assignment | ✓ | ✓ | | | |
| Issue invoices and corrections | `billing.collect` (unchanged) | Property assignment | ✓ | ✓ | ✓ | ✓ | |
| Financial report figures | `reports.financial` (unchanged) | Property assignment | ✓ | ✓ | | ✓ | |

Every policy operation is property-scoped. Callers must be assigned to the property or hold
`properties.all`. Otherwise they get `404`, and they get `403` when a permission is missing. Migration 0008
grants the new codes only to existing **Owner** system roles. Other roles get them when the matrix is
approved, or when a tenant owner edits roles. Role templates for **new** tenants already follow the
provisional matrix above (`auth.SystemRoles`).

## Worked examples (acceptance set)

Unless stated otherwise, the examples use property `harbor` in `America/New_York`. They book 2 rooms for
3 nights at 10,000 minor units per night, with tax at 1,000 bps (10%) exclusive. That gives room
charges of 60,000, tax of 6,000, and a grand total of 66,000. The deposit option captures 30%, which is
19,800. The **Legacy** column is what the system does today and is covered by regression tests. The
**Proposed** column shows an illustrative rule for the operator review. It is **not approved**.

### C-1 Cancellation before the cutoff

Arrival 2027-03-15. Proposed cutoff: 1 day before arrival at 18:00 local. The guest cancels at
2027-03-14 17:59 EDT.

| | Legacy | Proposed (cutoff, late fee `first_night`) |
|---|---|---|
| Fee | none | none (before cutoff) |
| Credits | all 6 nights of room and tax (66,000) | same |
| Rooms | released immediately | same |
| Deposit 19,800 | remains as a credit balance; staff refund it through `POST /payments/{id}/refunds` | same |

### C-2 Cancellation after the cutoff

Same booking, cancelled at 2027-03-14 18:00 EDT (exactly at the cutoff; the cutoff instant is inclusive).

| | Legacy | Proposed |
|---|---|---|
| Fee | none | first night retained on both rooms: 2 × (10,000 + 1,000) = 22,000 |
| Credits | 66,000 | nights 2-3 on both rooms: 44,000 |
| Balance after deposit | −19,800 (refund owed) | 22,000 − 19,800 = 2,200 due |
| With override (waive, reason required) | n/a | 66,000 credited; assessment records `overridden: true` |

### C-3 Cutoff across a daylight-saving change

Arrival 2027-03-15. New York switches to EDT on 2027-03-14 at 02:00. Cutoff: 1 day before arrival at
18:00. The cutoff instant is 2027-03-14 18:00 EDT, which is **22:00 UTC**, not 23:00 UTC. The engine builds
the wall-clock time field by field in the property's IANA zone (`dates.LocalInstant`), so this holds.
Unit test: `policy/terms_test.go`.

### N-1 No-show

Arrival 2027-03-15. The no-show earliest time is 23:00 local. Staff record the no-show at 2027-03-15 23:05 EDT.

| | Legacy | Proposed (fee `first_night`) |
|---|---|---|
| Allowed before 23:00? | no, `409 BUSINESS_DATE_RULE`, unless overridden with `reservations.policy_override` | same |
| Fee | first night retained on both rooms (22,000) | same |
| Rooms | released | released |
| Deposit | applied to the retained charges; balance 2,200 due | same |

### I-1 Invoice numbering continuity

Property `harbor` has issued INV-000001 to INV-000041. A version with prefix `HBR-` and `minDigits` 5 is
published and activated. The next invoice is `HBR-00042`. Sequences continue and never reset. Issued
invoices keep their numbers and snapshots, and both formats stay unique per property.

### I-2 Invoice correction

Invoice INV-000007 overstated a minibar charge by 1,500. Correction: post a credit (`room_credit` or
`adjustment`) against the charge, then issue a new invoice (INV-000008). The issued invoice is never
modified. A credit-note document type is a pending finance decision.

### T-1 Tax-inclusive rounding

With a proposed inclusive rate of 1,000 bps, the nightly price 10,000 contains tax of
10,000 − round(10,000 × 10,000 / 11,000) = 10,000 − 9,091 = 909. The room charge is 9,091 and the tax is
909, so the guest pays 10,000. The sum over nights equals the sum of the per-night amounts, so there is
no aggregate re-rounding. Unit test: `policy/tax_test.go`.

### R-1 Reporting period that straddles a stay

Stay 2027-03-30 → 2027-04-02 (3 nights, 1 room, 10,000 per night). It was booked 2027-03-01. The report
for March is run on 2027-03-31.

| Metric | Legacy (`calculation=legacy`, `to` inclusive) | Preview (`calculation=stay_night`, half-open `end`) |
|---|---|---|
| Lodging revenue, March | 20,000 (nights 30 and 31, posted at booking) | 10,000 (night 30 only: the 31st has not been reached) |
| Occupied room nights | 1 if checked in on the 30th | 1 |
| ADR | 20,000 / 1 = 20,000 (**inflated by the advance posting**) | 10,000 / 1 = 10,000 |
| Cancelled on 03-20 instead | −30,000 lodging on 03-20 and +20,000 on 03-30/31 (net −10,000 shown in March) | 0: credits follow the night of the charge they reverse |

The preview basis counts only realized nights (before the property's current business date), for revenue
and for occupied and sellable room nights alike. It attributes credits
to the night of the charge they reverse. ADR's numerator is restricted to nights occupied by the same room
line, so the numerator and the denominator count the same population. Revenue retained from no-shows and
cancellations is reported separately as `unoccupiedRoomRevenue`. Whether to include it in lodging revenue is
pending.

## Migration baseline

Migration `0008_operating_policies` does the following:

1. Creates one legacy published version per existing property. A trigger creates one for every new property.
2. Pins every existing hold and reservation to its property's legacy version, and backfills
   `agreedTerms` from the property's current settings.
3. Leaves `document_sequences`, issued invoices, receipts, and posted folio entries untouched.
4. Adds explanation columns (`tax_rate_bps`, `tax_mode`, `list_rate_minor`) to `nightly_prices` for rows
   written from now on.

**Known gaps (documented, not reconstructed):** POC code did not record the historical tax rate per night,
the cutoff in force at booking time, or the agreed terms. For rows created before 0008, these columns are
`NULL`, and `agreedTerms.backfilled` is `true`. Amounts that were already posted or issued are preserved
exactly.

Verification: `internal/integration/policy_migration_test.go` migrates a database to 0007 and populates it
with an in-flight hold, a future booking, an issued invoice, and a partial refund. It then applies 0008 and
checks pinning, sequence continuity, and amount preservation. The test also runs 0008 on a clean database.
