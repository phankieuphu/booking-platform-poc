# Data dictionary

Source of truth: `backend/migrations/0001_foundation.up.sql` through `0007_operations.up.sql`, plus
`schema_migrations`, which `internal/platform/migrate` creates. This document describes all 50 application
tables.

## Conventions

| Topic | Rule |
|---|---|
| Identifiers | `uuid` primary keys, generated in Go (`internal/platform/ids`). Join and child tables use composite primary keys. |
| Tenant-aware keys | Tenant-owned tables declare `UNIQUE (tenant_id, id)`. Property-owned tables also declare `UNIQUE (tenant_id, property_id, id)`. Child rows reference parents through these composite keys, for example `FOREIGN KEY (tenant_id, property_id, room_id) REFERENCES rooms (tenant_id, property_id, id)`, so the database itself rejects a cross-tenant or cross-property reference. Below, "composite FK" means this pattern. |
| RLS scope | **tenant**: `app_enable_tenant_rls`, so rows are visible and writable to `hotel_app` only when `tenant_id = app_current_tenant()`. **property**: tenant RLS plus a `property_id` column. Property scoping (assignment or `properties.all`) is enforced by the API (`auth.PropertyScope`), and every query filters by `property_id`. **global**: no RLS, because the table is not tenant data. Grants are listed where they matter. **platform-read**: a `platform_read` policy also lets `hotel_platform` SELECT all rows. |
| Money | `bigint` minor units (`*_minor`, for example cents, or yen for JPY) plus an explicit ISO 4217 `currency char(3)`. One currency per property (`properties.currency`). Never floating point. |
| Quantities | Stock quantities are `numeric(20,6)` in the material's base unit. The API enforces `materials.decimal_places` (0 to 6). |
| Time | `timestamptz` columns (`*_at`) are UTC instants. `date` columns named `business_date`, `night`, `arrival`, `departure`, and `daterange` columns (`stay`, `during`) are **property-local civil dates**: the business date is the date in the property's `timezone` (`dates.BusinessDate`). Ranges are half-open `[from, to)` and checked non-empty and finite. |
| Authoritative vs derived | **A** = authoritative record. **D** = derived, cache, or snapshot that can be recomputed or is maintained transactionally from authoritative rows. Reports are never stored; `internal/modules/reporting` recomputes them from allocations, blocks, and folio entries. |
| Append-only | `hotel_app` has only `SELECT, INSERT` on `audit_events`, `folio_entries`, `invoices`, `invoice_lines`, `receipts`, `stock_movements`, `room_state_history`, `processed_events`, `notifications`. On `nightly_prices` it may only `UPDATE (superseded_at)`. |

---

## Foundation and access (0001, 0002) — module `access`

### platform_settings
- **Purpose:** platform-wide key/value configuration, edited in the platform portal (`PATCH /platform/settings`).
- **Keys:** PK `key` (regex `^[a-z][a-z0-9_.]{1,63}$`).
- **Columns:** `value jsonb`, `updated_at`, `updated_by uuid` (no FK).
- **RLS:** global, no RLS. `hotel_app` SELECT; `hotel_platform` SELECT/INSERT/UPDATE.
- **A.**

### tenants
- **Purpose:** a hotel business, the isolation boundary.
- **Keys:** PK `id`; UNIQUE `slug`.
- **Columns:** `name`, `legal_name`, `status` (`active` | `suspended`), `branding jsonb` (for example `brandPrimaryColor`, `logoUrl`), `settings jsonb` (for example support email, invoice footer), `created_at`, `updated_at`.
- **RLS:** custom. `hotel_app` can read its own tenant, plus tenants where the current identity has an active membership (used by the tenant picker), and can insert or update only its own tenant. `platform_read` for `hotel_platform`.
- **A.**

### identities
- **Purpose:** a global login (staff or platform admin). Not tenant data; one identity may belong to many tenants.
- **Keys:** PK `id`; UNIQUE `email_normalized`.
- **Columns:** `email`, `password_hash` (bcrypt cost 11), `full_name`, `is_platform_admin`, `status` (`active` | `disabled`), `created_at`.
- **RLS:** global. `hotel_app` SELECT/INSERT/UPDATE; `hotel_platform` SELECT.
- **PII:** email, name.
- **A.**

### permissions
- **Purpose:** reference catalogue of 23 permission codes, seeded by the migration. Code checks these codes, never role names.
- **Keys:** PK `code`.
- **RLS:** global, read-only for runtime roles.
- **A** (reference data).

### roles
- **Purpose:** tenant-defined bundles of permissions. Five system templates are created per tenant (Owner, Manager, Receptionist, Housekeeping, Accountant; `auth.SystemRoles`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, name)`; FK `tenant_id` to `tenants`.
- **Columns:** `name`, `description`, `is_system`, `created_at`.
- **RLS:** tenant.
- **A.**

### role_permissions
- **Purpose:** grants a permission code to a role.
- **Keys:** PK `(role_id, permission_code)`; composite FK `(tenant_id, role_id)` to `roles`, ON DELETE CASCADE; FK `permission_code` to `permissions`.
- **RLS:** tenant.
- **A.**

### memberships
- **Purpose:** an identity's membership in a tenant (staff record).
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, identity_id)`; FKs `tenant_id`, `identity_id`.
- **Columns:** `status` (`active` | `disabled`), `created_at`.
- **RLS:** custom. Readable when the row is in the current tenant or belongs to the current identity (tenant picker). Insert and update are limited to the current tenant. `platform_read` for `hotel_platform` (staff counts).
- **A.**

### membership_roles
- **Purpose:** roles held by a membership. Effective permissions are the union of these roles' permissions.
- **Keys:** PK `(membership_id, role_id)`; composite FKs `(tenant_id, membership_id)` to `memberships` (CASCADE) and `(tenant_id, role_id)` to `roles`.
- **RLS:** tenant.
- **A.**

### sessions
- **Purpose:** server-side sessions for staff and platform logins. Each row stores only the SHA-256 of the token.
- **Keys:** PK `id`; UNIQUE `token_hash`; FKs `identity_id`, `tenant_id` (null for platform sessions).
- **Columns:** `kind` (`staff` | `platform`), `csrf_token`, `created_at`, `expires_at` (default TTL 12 h, `SESSION_TTL`), `revoked_at`.
- **RLS:** global. Sessions are looked up before any tenant context exists. `hotel_app` SELECT/INSERT/UPDATE; `hotel_platform` SELECT/UPDATE.
- **A.**

### audit_events
- **Purpose:** append-only audit trail for staff commands and platform-admin reads and writes.
- **Keys:** PK `id`; FKs `tenant_id` (nullable), `actor_identity_id`. `property_id` is not FK-constrained.
- **Columns:** `action` (for example `reservation.checked_in`, `payment.requested`, `platform.tenant.viewed`), `target_type`, `target_id text`, `reason`, `metadata jsonb`, `request_id`, `occurred_at` (UTC).
- **RLS:** custom. `hotel_app` reads its tenant and inserts its tenant or `NULL`. `hotel_platform` reads all and inserts only `tenant_id IS NULL` (platform actions). Append-only for both roles.
- **A.**

---

## Properties and rooms (0003) — module `property`

### properties
- **Purpose:** a hotel property within a tenant. Holds the policies that drive booking and billing.
- **Keys:** PK `id`; UNIQUE `slug` (globally unique, used in public URLs), `(tenant_id, id)`; FK `tenant_id`.
- **Columns:** `name`, `status` (`draft` | `published` | `archived`; only published properties of active tenants resolve publicly), `timezone` (IANA; defines the business date), `currency`, `description`, `address`, `contact_email`, `contact_phone`, `amenities text[]`, `check_in_time`, `check_out_time`, `arrival_cutoff_time` (default 22:00; same-day online bookings close then), `no_show_cutoff_time` (default 23:00), `hold_minutes` (1 to 60, default 10), `tax_rate_bps` (0 to 10000, default 0), `created_at`, `updated_at`.
- **RLS:** tenant, plus `platform_read`.
- **A.**

### property_assignments
- **Purpose:** which properties a staff member may access. This is separate from membership. Holders of `properties.all` do not need rows here.
- **Keys:** PK `(membership_id, property_id)`; composite FKs `(tenant_id, membership_id)` to `memberships` (CASCADE) and `(tenant_id, property_id)` to `properties`.
- **RLS:** tenant.
- **A.**

### buildings
- **Purpose:** physical buildings of a property.
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, code)`; composite FK to `properties`.
- **Columns:** `code` (uppercase), `name`.
- **RLS:** property.
- **A.**

### floors
- **Purpose:** floors within a building.
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(building_id, level)`; composite FK `(tenant_id, property_id, building_id)` to `buildings`.
- **Columns:** `level` (-10 to 300), `name`.
- **RLS:** property.
- **A.**

### room_types
- **Purpose:** the sellable category guests choose (customers book room types, not rooms).
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, code)`; composite FK to `properties`.
- **Columns:** `code`, `name`, `description`, `max_adults`, `max_children`, `max_occupancy`, `base_rate_minor` (fallback nightly rate in property currency), `amenities`, `is_published`.
- **RLS:** property.
- **A.**

### rooms
- **Purpose:** physical rooms. The unit of inventory.
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, number)`; composite FKs to `room_types`, `buildings`, `floors`.
- **Columns:** `number`, `housekeeping_status` (`clean` | `dirty` | `cleaning` | `inspected`; check-in requires `clean` or `inspected` unless overridden), `is_active` (inactive rooms are neither sellable nor counted in reports), `notes`.
- **RLS:** property, plus `platform_read`.
- **A** (housekeeping status is the current operational state; its history is in `room_state_history`).

### room_blocks
- **Purpose:** maintenance and out-of-service intervals that make a room unsellable.
- **Keys:** PK `id`; composite FK to `rooms`. Exclusion constraint `room_blocks_no_overlap EXCLUDE USING gist (room_id WITH =, during WITH &&) WHERE status = 'active'`.
- **Columns:** `kind` (`maintenance` | `out_of_service`), `during daterange` (business dates, half-open), `reason`, `status` (`active` | `cancelled`), `created_by`, `created_at`.
- **RLS:** property.
- **A.** Reports subtract rooms with any active block on a night from sellable nights.

### room_state_history
- **Purpose:** append-only history of housekeeping, block, and occupancy transitions.
- **Keys:** PK `id`; composite FK to `rooms`.
- **Columns:** `change_type` (`housekeeping` | `block` | `occupancy`), `from_value`, `to_value`, `reason`, `actor_id`, `occurred_at` (UTC).
- **RLS:** property. INSERT-only for `hotel_app`.
- **A** (audit trail).

### rate_plans
- **Purpose:** named nightly prices per room type. Public plans are offered online. Non-public plans (for example corporate) are staff-only.
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, code)`; composite FK to `room_types`.
- **Columns:** `code`, `name`, `nightly_rate_minor`, `is_public`, `refundable`, `is_active`.
- **RLS:** property.
- **A.**

### seasonal_rules
- **Purpose:** date- and weekday-based rate adjustments.
- **Keys:** PK `id`; composite FKs to `properties`, `room_types` (optional), `rate_plans` (optional).
- **Columns:** `name`, `during daterange` (business dates), `days_of_week` bitmask (Mon=1 to Sun=64), `adjustment_kind` (`percent`, stored in basis points, -10000 to 100000, so -100% to +1000%; the API takes a percentage | `amount`, minor units | `override`, minor units, at least 0), `adjustment_value`, `priority`, `is_active`.
- **RLS:** property.
- **A** (pricing input; confirmed prices are snapshotted in `nightly_prices`).

---

## Booking (0004) — module `booking`

### guests
- **Purpose:** guest profiles, tenant-wide. A property sees a guest only if the guest was created there or is linked to one of its reservations (`guestVisible` in `booking/guests.go`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`; composite FK `(tenant_id, created_property_id)` to `properties`.
- **Columns:** `first_name`, `last_name`, `email`, `email_normalized` (lowercase, trimmed), `phone`, `nationality char(2)`, `document_number`, `notes`, `created_at`, `updated_at`.
- **RLS:** tenant (property visibility enforced in queries).
- **PII:** all contact and identity fields.
- **A.** Public checkout always inserts a new profile and never matches an existing one (ADR 0007).

### guest_preferences
- **Purpose:** key/value preferences per guest.
- **Keys:** PK `(guest_id, key)`; composite FK `(tenant_id, guest_id)` to `guests` (CASCADE).
- **RLS:** tenant.
- **A.**

### holds
- **Purpose:** a short-lived reservation of physical rooms during public checkout, with an immutable price quote.
- **Keys:** PK `id`; UNIQUE `token_hash` (SHA-256 of the bearer hold token returned to the browser), `(tenant_id, property_id, id)`; composite FK to `properties`.
- **Columns:** `status` (`active` | `consumed` | `expired` | `released`), `arrival`, `departure` (business dates), `adults`, `children`, `currency`, `quote jsonb` (priced lines and totals), `total_minor`, `expires_at` (UTC; `created_at + hold_minutes`), `reservation_id` (set when consumed), `created_at`, `policy_version_id` (0008; the policy version in effect when the quote was created, inherited by the booking).
- **RLS:** property.
- **A** for status and expiry. `quote` is a **D** snapshot that is frozen at hold time and used verbatim at checkout.

### reservations
- **Purpose:** a confirmed booking for one or more rooms over one stay.
- **Keys:** PK `id`; UNIQUE `booking_reference` (for example `HB-7K2M-Q9XD-4TRA`, 60 random bits), `hold_id`, `(tenant_id, property_id, id)`; composite FKs to `properties`, `guests (primary_guest_id)`, `holds`.
- **Columns:** `source` (`direct_web` | `walk_in` | `phone` | `corporate` | `other`); `status` (`confirmed` | `checked_in` | `checked_out` | `cancelled` | `no_show`); `payment_status` (`unpaid` | `partially_paid` | `paid` | `refunded`); `arrival`, `departure` (business dates; departure exclusive); `adults`, `children`; `currency`; `room_total_minor`, `discount_total_minor`, `fee_total_minor`, `tax_total_minor`, `grand_total_minor`, `original_total_minor`; `discount jsonb`; `notes`; `cancel_reason`; `cancelled_at`, `checked_in_at`, `checked_out_at`, `no_show_at` (UTC); `created_by`; `version` (optimistic concurrency for PATCH); `policy_version_id` (0008; pinned policy, composite FK to `policy_versions`); `agreed_terms jsonb` (0008; guest-visible tax, cancellation, and no-show terms agreed at booking; `backfilled: true` for rows that existed before 0008).
- **RLS:** property.
- **A** for `status`, dates, and party. **D** for the `*_total_minor` columns, which `recomputeTotals` recomputes from current `nightly_prices`, and for `payment_status`, which `billing.PaymentStatus` recomputes from folio totals after every payment or refund.

### reservation_guests
- **Purpose:** guests attached to a reservation. Exactly one has `is_primary`.
- **Keys:** PK `(reservation_id, guest_id)`; composite FKs to `reservations` and `guests`.
- **RLS:** property.
- **A.**

### reservation_lines
- **Purpose:** one booked room (room type, optional rate plan, party split) within a reservation.
- **Keys:** PK `id`; UNIQUE `(reservation_id, line_no)`, `(tenant_id, property_id, id)`; composite FKs to `reservations`, `room_types`, `rate_plans`.
- **Columns:** `line_no` (1 to 50), `adults`, `children`, `status` (`active` | `cancelled`).
- **RLS:** property.
- **A.**

### room_allocations
- **Purpose:** assignment of a physical room to a hold or reservation line for a date range. This is the inventory ledger.
- **Keys:** PK `id`; composite FKs to `rooms`, `holds`, `reservations`, `reservation_lines`. Exclusion constraint `room_allocations_no_double_booking EXCLUDE USING gist (room_id WITH =, stay WITH &&) WHERE status IN ('held','confirmed','in_house')`, the final guarantee against double booking.
- **Columns:** `line_no`, `stay daterange` (business dates, half-open), `status` (`held` | `confirmed` | `in_house` | `completed` | `released`), `release_reason` (for example `hold_expired`, `transferred`, `date_change`, `cancelled`), `created_at`, `updated_at`.
- **Checks:** either `hold_id` or `reservation_id` is set; non-held, non-released rows must have `reservation_id`.
- **RLS:** property.
- **A.** Occupied room nights in reports are allocation nights in status `in_house` or `completed`. A transfer is two segments of the same line.

### nightly_prices
- **Purpose:** the confirmed price per reservation line per night. Revisions are appended and superseded rows are kept.
- **Keys:** PK `id`; UNIQUE `(reservation_line_id, night, revision)`, partial UNIQUE `(reservation_line_id, night) WHERE superseded_at IS NULL`; composite FKs to `reservations`, `reservation_lines`.
- **Columns:** `night` (business date), `revision`, `currency`, `rate_minor`, `discount_minor` (at most `rate_minor`), `tax_minor`, `rate_source`, `superseded_at`, `created_at`.
- **RLS:** property. `hotel_app` may only update `superseded_at`.
- **A** as the price snapshot. Date changes keep the price of overlapping nights unless the change asks to reprice.

---

## Billing (0005) — module `billing`

### folios
- **Purpose:** the account that collects charges, credits, payments, and refunds, normally one per reservation.
- **Keys:** PK `id`; UNIQUE `reservation_id`, `(tenant_id, property_id, id)`; composite FKs to `properties`, `reservations`, `guests`.
- **Columns:** `currency`, `status` (`open` | `closed`), `created_at`.
- **RLS:** property.
- **A.** Balances are **D**: `FolioTotals` sums `folio_entries`.

### payment_operations
- **Purpose:** a capture or refund against the payment provider or a manual tender. This is the payment lifecycle, kept separate from the reservation lifecycle.
- **Keys:** PK `id`; UNIQUE `provider_operation_id` (`op_<uuid>`, stable across retries), `(tenant_id, property_id, id)`; composite FKs to `folios` and, for refunds, `original_payment_id` to `payment_operations`. CHECK: `kind = 'refund'` if and only if `original_payment_id` is set.
- **Columns:** `kind` (`capture` | `refund`), `method` (`cash` | `card_terminal` | `bank_transfer` | `simulated_online`), `status` (`pending` | `succeeded` | `failed`), `amount_minor` (greater than 0, at most 2^53-1), `currency`, `provider` (`manual` | `simulator`), `provider_reference`, `simulator_token`, `purpose` (`deposit` | `payment` | `refund`), `reason`, `note`, `failure_code`, `attempts`, `requested_by`, `business_date` (property-local), `created_at`, `completed_at` (UTC).
- **RLS:** property.
- **A.**

### folio_entries
- **Purpose:** immutable financial ledger. Corrections are new `credit` entries that reference the charge they offset. Nothing is updated or deleted.
- **Keys:** PK `id`; UNIQUE `payment_operation_id` (a payment posts at most once), `(tenant_id, property_id, id)`; composite FKs to `folios`, `folio_entries (applies_to_entry_id)`, `payment_operations`, `reservation_lines`, `nightly_prices`.
- **Columns:** `entry_type` (`charge` | `credit` | `payment` | `refund`), `category` (`room` | `fee` | `tax` | `other` | `payment`), `credit_kind` (`discount` | `adjustment` | `cancellation` | `no_show` | `early_departure` | `reprice`), `amount_minor` (always positive; the sign comes from `entry_type`), `currency`, `business_date` (property-local; room charges use the stay night), `description`, `posted_by`, `posted_at` (UTC).
- **Checks:** credits have `credit_kind` and `applies_to_entry_id`; payment and refund entries have `payment_operation_id` and category `payment`.
- **RLS:** property. Append-only.
- **A.** Reporting derives lodging revenue (room charges minus room credits), fees, tax, payments, and refunds from this table by `business_date`.

### document_sequences
- **Purpose:** gapless per-property counters for invoice and receipt numbers. The row is locked until commit.
- **Keys:** PK `(property_id, kind)`; composite FK to `properties`.
- **Columns:** `kind` (`invoice` | `receipt`), `next_value`.
- **RLS:** property.
- **A.**

### invoices
- **Purpose:** an issued invoice: a frozen snapshot of a folio at issue time.
- **Keys:** PK `id`; UNIQUE `(property_id, sequence)`, `(property_id, invoice_number)`, `(tenant_id, property_id, id)`; composite FK to `folios`.
- **Columns:** `policy_version_id`, `numbering jsonb` (`prefix`, `minDigits`, `sequence`), `tax_breakdown jsonb` (0008; NULL on invoices issued earlier); `sequence`, `invoice_number` (policy prefix + padded per-property sequence; legacy `INV-000001`), `status` (`issued`), `currency`, `charges_minor`, `credits_minor`, `tax_minor`, `total_minor`, `paid_minor`, `balance_minor`, `bill_to jsonb`, `footer_text`, `business_date`, `issued_by`, `issued_at`.
- **RLS:** property. Append-only.
- **D** (snapshot of folio totals), but immutable once issued.

### invoice_lines
- **Purpose:** the folio entries included in an invoice, copied at issue time.
- **Keys:** PK `(invoice_id, line_no)`; UNIQUE `id`; composite FKs to `invoices` and `folio_entries`.
- **Columns:** `entry_type`, `category`, `description`, `business_date`, `amount_minor`.
- **RLS:** property. Append-only.
- **D** (snapshot).

### receipts
- **Purpose:** evidence of one succeeded payment or refund.
- **Keys:** PK `id`; UNIQUE `payment_operation_id`, `(property_id, receipt_number)`; composite FKs to `folios`, `payment_operations`.
- **Columns:** `receipt_number` (`RCT-000001` per property), `kind` (`payment` | `refund`), `payment_id` (for refunds, the original capture), `method`, `amount_minor`, `currency`, `issued_at`.
- **RLS:** property. Append-only.
- **A.**

### idempotency_records
- **Purpose:** stored results for requests that carry an `Idempotency-Key` (public booking, record payment, refund). Written in the same transaction as the operation.
- **Keys:** PK `id`; UNIQUE `(tenant_id, scope, key)`; FK `tenant_id`.
- **Columns:** `scope` (for example `public.booking:<propertyId>`), `key` (8 to 200 characters), `fingerprint bytea` (SHA-256 of the canonical request), `response_status`, `resource_type`, `resource_id`, `created_at`.
- **RLS:** tenant.
- **A.**

### simulator_operations
- **Purpose:** the simulated payment provider's own ledger. It models the external side and is **not tenant data**.
- **Keys:** PK `provider_operation_id`.
- **Columns:** `kind`, `amount_minor`, `currency`, `token` (`sim_approve` | `sim_decline` | `sim_async_approve` | `sim_async_decline` | `sim_timeout`), `status` (`succeeded` | `declined` | `error` | `processing`), `provider_reference`, `call_count`, `created_at`, `updated_at`.
- **RLS:** global, no RLS. `hotel_app` SELECT/INSERT/UPDATE. Replaced by a real gateway in production.
- **A** (for the provider side only).

---

## Materials and stock (0006) — module `materials`

### units
- **Purpose:** tenant catalogue of base units (`piece`, `bottle`, `kg`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, code)`.
- **RLS:** tenant. **A.**

### material_categories
- **Purpose:** tenant catalogue of material categories (`Linen`, `Amenities`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, name)`.
- **RLS:** tenant. **A.**

### suppliers
- **Purpose:** tenant supplier directory.
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, name)`.
- **Columns:** `contact_email`, `contact_phone`, `lead_time_days`, `notes`, `is_active`, `created_at`.
- **RLS:** tenant. **A.**

### materials
- **Purpose:** tenant-wide material master (SKU), shared by all properties.
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(tenant_id, sku)`; composite FKs to `material_categories`, `units`, `suppliers (default_supplier_id)`.
- **Columns:** `sku`, `name`, `decimal_places` (0 to 6), `tracks_lots`, `is_active`, `created_at`.
- **RLS:** tenant. **A.**

### departments
- **Purpose:** property departments used to attribute consumption and waste (for example `HK`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, code)`; composite FK to `properties`.
- **RLS:** property. **A.**

### storage_locations
- **Purpose:** places where stock is held at a property (for example `MAIN`, `F1`).
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`, `(property_id, code)`; composite FK to `properties`.
- **RLS:** property. **A.**

### material_lots
- **Purpose:** lots with optional expiry for lot-tracked materials.
- **Keys:** PK `id`; UNIQUE `(tenant_id, id)`, `(material_id, lot_code)`; composite FK to `materials`.
- **Columns:** `lot_code`, `expiry_date` (civil date), `created_at`.
- **RLS:** tenant. **A.**

### stock_balances
- **Purpose:** current on-hand quantity per location, material, and lot.
- **Keys:** PK `id`; `UNIQUE NULLS NOT DISTINCT (location_id, material_id, lot_id)`; composite FKs to `storage_locations`, `materials`, `material_lots`. CHECK `stock_balances_nonnegative (quantity >= 0)`.
- **Columns:** `quantity numeric(20,6)`, `updated_at`.
- **RLS:** property.
- **D**: a projection of `stock_movements`, kept in step in the same transaction as each movement, under an advisory lock plus row locks taken in id order. The latest `stock_movements.balance_after` for a key equals the balance.

### stock_movements
- **Purpose:** append-only stock ledger. A transfer is two rows that share `movement_group_id`.
- **Keys:** PK `id`; composite FKs to `storage_locations`, `materials`, `material_lots`, `departments`, `rooms`, `suppliers`.
- **Columns:** `movement_group_id`, `movement_type` (`receipt` | `consumption` | `transfer_out` | `transfer_in` | `adjustment_in` | `adjustment_out` | `waste`), `quantity` (greater than 0), `direction` (-1 | 1), `balance_after` (at least 0), `department_id`, `room_id` (attribution for consumption and waste), `supplier_id`, `unit_cost_minor` (receipts), `reason` (required for waste and adjustments), `business_date` (property-local), `actor_id`, `occurred_at` (UTC).
- **RLS:** property. Append-only.
- **A.**

### stock_thresholds
- **Purpose:** reorder threshold per property and material.
- **Keys:** PK `(property_id, material_id)`; composite FKs to `properties`, `materials`.
- **Columns:** `min_quantity`, `updated_at`.
- **RLS:** property. **A.** Low-stock alerts (`GET /low-stock-alerts`) are **D**, computed live by comparing balances with thresholds.

---

## Outbox and notifications (0007) — package `outbox`, `internal/worker`

### outbox_events
- **Purpose:** transactional outbox. Integration events are written in the same transaction as the business change.
- **Keys:** PK `id`; FK `tenant_id`.
- **Columns:** `event_type` (`booking.confirmed`, `reservation.cancelled`, `payment.capture_requested`, `payment.refund_requested`, `receipt.issued`, `stock.low`), `aggregate_type`, `aggregate_id`, `payload jsonb`, `status` (`pending` | `processing` | `done` | `dead`), `attempts`, `max_attempts` (default 8), `available_at` (next attempt; exponential backoff capped at 5 min), `locked_until` (lease), `last_error` (truncated to 1000 characters), `created_at`, `processed_at`.
- **RLS:** tenant. The worker claims across tenants only through `SECURITY DEFINER app_claim_outbox_events` (`FOR UPDATE SKIP LOCKED`), which returns IDs, and then processes each event in that event's tenant scope.
- **A** (delivery state).

### processed_events
- **Purpose:** idempotency guard for side-effecting handlers. One row per event and handler, inserted in the same transaction as the side effect.
- **Keys:** PK `(event_id, handler)`; FK `tenant_id`.
- **RLS:** tenant. Append-only. **A.**

### notifications
- **Purpose:** outbound notification records, the POC's stand-in for email.
- **Keys:** PK `id`; UNIQUE `(event_id, kind)`; FK `tenant_id`.
- **Columns:** `event_id`, `kind` (the event type), `recipient` (guest or property email), `subject`, `payload`, `created_at`.
- **RLS:** tenant. Append-only.
- **PII:** recipient email.
- **D** (produced from events).

---

## Operating policies (0008) — module `policy`

See [ADR 0010](adr/0010-versioned-operating-policies.md) and [operating policies](policies/operating-policies.md).

### property_policy_settings
- **Purpose:** per-property activation switch (`enabled`, default `false`) and the row locked to serialise publication.
- **Keys:** PK `property_id`; composite FK to `properties`.
- **RLS:** property. **A.**

### policy_versions
- **Purpose:** draft and published rule sets (tax, cancellation, no-show, invoice numbering).
- **Keys:** PK `id`; UNIQUE `(tenant_id, property_id, id)`; partial UNIQUE: one legacy version, one draft, one publication per `effective_from`, unique `version_no` per property.
- **Columns:** `status` (`draft` | `published`), `is_legacy` (reads live property settings), `rules jsonb`, `revision` (draft precondition), `version_no`, `effective_from` (UTC), `published_at`, `published_by`, `publish_reason`, `sign_off_reference`, `based_on_version_id`.
- **Rules:** a trigger rejects any update or delete of a published row (`policy_versions_immutable`), and another keeps the published timeline linear (`policy_versions_timeline`). A trigger on `properties` creates the legacy version for each new property.
- **RLS:** property. **A.**

### policy_publications
- **Purpose:** append-only history of publications (`published`) and activation changes, with actor, versions, reason, and sign-off reference.
- **RLS:** property. Append-only.

### reservation_fee_assessments
- **Purpose:** the cancellation or no-show assessment applied to a reservation, exactly once per kind (UNIQUE `(reservation_id, kind)`).
- **Columns:** `policy_version_id`, `fee_rule jsonb`, `method` (`none` | `retained_nights` | `fee_charge`), `cutoff_at`, `before_cutoff`, `evaluated_at`, `computed_minor`, `applied_minor` (≤ computed), `fee_overridden`, `cutoff_overridden`, `override_reason` (required with an override), `fee_entry_id` (the posted `fee` charge), `inputs jsonb`, `assessed_by`.
- **RLS:** property. Append-only. **A.**

### Added columns
- `nightly_prices.tax_rate_bps`, `tax_mode`, `list_rate_minor`: the inputs that explain each night's tax. NULL for nights priced before 0008 (not reconstructed).

## Migration bookkeeping

### schema_migrations
- Created by `internal/platform/migrate` (not by a numbered migration). It records the applied `version` and `name`. `migrate` runs as `hotel_migrator` and serializes concurrent runs with `pg_advisory_lock`.

## Summary: RLS scope by table

| Scope | Tables |
|---|---|
| Global, no RLS | `platform_settings`, `identities`, `permissions`, `sessions`, `simulator_operations`, `schema_migrations` |
| Tenant, custom policies | `tenants`, `memberships`, `audit_events` |
| Tenant | `roles`, `role_permissions`, `membership_roles`, `guests`, `guest_preferences`, `idempotency_records`, `units`, `material_categories`, `suppliers`, `materials`, `material_lots`, `outbox_events`, `processed_events`, `notifications` |
| Property, tenant RLS plus `property_id` | `properties`, `property_assignments`, `buildings`, `floors`, `room_types`, `rooms`, `room_blocks`, `room_state_history`, `rate_plans`, `seasonal_rules`, `property_policy_settings`, `policy_versions`, `policy_publications`, `reservation_fee_assessments`, `holds`, `reservations`, `reservation_guests`, `reservation_lines`, `room_allocations`, `nightly_prices`, `folios`, `payment_operations`, `folio_entries`, `document_sequences`, `invoices`, `invoice_lines`, `receipts`, `departments`, `storage_locations`, `stock_balances`, `stock_movements`, `stock_thresholds` |
| Also readable by `hotel_platform` (`platform_read`) | `tenants`, `memberships`, `audit_events`, `properties`, `rooms` |

## Summary: business date vs UTC

| Property-local civil date | UTC instant (`timestamptz`) |
|---|---|
| `holds.arrival/departure`, `reservations.arrival/departure`, `room_allocations.stay`, `room_blocks.during`, `seasonal_rules.during`, `nightly_prices.night`, `folio_entries.business_date`, `payment_operations.business_date`, `invoices.business_date`, `invoice_lines.business_date`, `stock_movements.business_date`, `material_lots.expiry_date` | every `*_at` column: `created_at`, `updated_at`, `expires_at`, `checked_in_at`, `checked_out_at`, `cancelled_at`, `no_show_at`, `posted_at`, `issued_at`, `completed_at`, `occurred_at`, `effective_from`, `published_at`, `evaluated_at`, `cutoff_at`, `available_at`, `locked_until`, `processed_at`, `superseded_at`, `revoked_at` |
