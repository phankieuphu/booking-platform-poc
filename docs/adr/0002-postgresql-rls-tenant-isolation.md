# ADR 0002: PostgreSQL RLS, tenant-aware composite foreign keys, and separate runtime, platform, and migrator roles

## Status

Accepted (POC).

## Context

All tenants share one database and schema. A missing `WHERE tenant_id = ...` in any handler would leak data
across tenants, and connection pooling means session-level settings could also leak between requests.
Platform administrators need read access to directory data across tenants, but should not see tenant
operational data such as guests, folios, or stock. Migrations need DDL rights that running services must
not have.

## Decision

1. **Three login roles** (`backend/scripts/db-init.sql`):
   - `hotel_migrator` owns the schema and runs migrations only.
   - `hotel_app` is the API and worker runtime role: not an owner, `NOSUPERUSER NOBYPASSRLS`.
   - `hotel_platform` serves the platform-admin API routes only (`db.InPlatform`). It is `NOBYPASSRLS` and
     can read tenant data only through explicit `platform_read` policies on `tenants`, `memberships`,
     `properties`, `rooms`, and `audit_events`.
2. **Transaction-local tenant context.** `db.InTenant` opens a transaction and runs
   `set_config('app.tenant_id', $1, true), set_config('app.identity_id', $2, true)`. The policies read
   these through `app_current_tenant()` and `app_current_identity()`. `Unscoped` sets no context, so all
   tenant rows are hidden.
3. **Default-deny RLS on every tenant table** through `app_enable_tenant_rls(tbl)`:
   `USING (tenant_id = app_current_tenant()) WITH CHECK (tenant_id = app_current_tenant())`. There are
   hand-written policies only where needed: `tenants`, `memberships` (an identity sees its own
   memberships for the tenant picker), and `audit_events`.
4. **Composite tenant-aware foreign keys.** Parents expose `UNIQUE (tenant_id, id)` or
   `UNIQUE (tenant_id, property_id, id)`, and children reference these tuples. Even a buggy query running
   inside the right tenant cannot link a reservation to another property's room.
5. **SECURITY DEFINER resolvers** handle anonymous or cross-tenant entry points:
   `app_resolve_public_property`, `app_resolve_booking_reference`, `app_resolve_payment_operation`,
   `app_claim_outbox_events`, `app_active_tenant_ids`, `app_outbox_backlog`, and
   `app_identity_membership_count`. Each returns identifiers only. The caller then switches to a tenant
   scope.
6. **API-level authorization** is layered on top: permission codes (`auth.Require`) and property
   assignment (`auth.PropertyScope`, which returns 404 outside scope).
7. **Append-only grants** on financial and audit tables (see the data dictionary).

## Alternatives considered

- **Application-only filtering.** One missed predicate leaks data. Rejected.
- **Schema per tenant or database per tenant.** Stronger isolation, but migrations, pooling, and
  cross-tenant platform views all become harder, and it is disproportionate at POC scale. It remains an
  option for future premium tenants.
- **Session-level `SET app.tenant_id`.** Risks leaking context through the pool. Rejected in favor of
  `is_local = true`.
- **`BYPASSRLS` for the platform role.** Simpler, but it would expose all tenant data to platform tooling.
  Rejected.

## Consequences

- Isolation holds even when application code is wrong, and integration tests connect as the real
  non-owner roles (`backend/README.md`).
- Every tenant query must run inside `InTenant`. Background work has to find tenants through a definer
  function first, and the worker does exactly this.
- RLS adds per-row predicate cost. Indexes lead with `tenant_id` or `property_id` to keep it cheap.
- New tables must remember to call `app_enable_tenant_rls` and declare the composite keys. Code review
  should check this.
- The migrator role must never be configured on api or worker tasks.
