# ADR 0010: Versioned, property-scoped operating policies pinned at quote time

## Status

Accepted (engine and versioning). The individual rule values are **pending operator sign-off**; see
[operating policies](../policies/operating-policies.md). This ADR extends ADR 0007. It does not supersede it,
because the ADR 0007 defaults remain the active legacy baseline.

## Context

Tax, invoice numbering, cancellation, and no-show rules were hard-coded POC defaults (ADR 0007). Hotels need
to configure them. They decide what guests agree to at checkout, what staff can do after booking, and what
appears on invoices and in reports. Changing a rule must never change the obligations of an existing
booking, charge a fee twice, or renumber an issued document. Operators have not yet approved the new rules.

## Decision

1. **Versions.** `policy_versions` rows are scoped by tenant and property. Each row is a `draft` or is
   `published` with a UTC `effective_from`. A trigger rejects any update or delete of a published row.
   Drafts carry a `revision` that every edit and publication must quote (optimistic concurrency).
2. **Timeline.** The versions published for a property form a linear timeline. A publication must take effect
   no earlier than now, and later than every existing publication. A unique index on
   `(property_id, effective_from)` backs this, and publication is serialized by locking the property's
   `property_policy_settings` row. The applicable version at instant *t* is the latest published version
   with `effective_from <= t`.
3. **Legacy baseline.** Each property has exactly one `is_legacy` version, which reproduces POC behavior. It
   reads the live property settings that POC code used, so nothing changes for existing data.
4. **Activation.** `property_policy_settings.enabled` defaults to `false`. While it is off, resolution always
   returns the legacy version. This gives a per-property release switch that affects only new transactions.
5. **Pinning.** A hold stores the version resolved when it is created. Its booking inherits that version and
   snapshots the guest-visible terms (`reservations.agreed_terms`). Cancellation, no-show, and repricing
   evaluate the pinned version. Staff can re-pin to the current version only through an explicit
   `applyCurrentPolicy` reservation edit, which is audited.
6. **Fees once.** `reservation_fee_assessments` is unique on `(reservation_id, kind)`. It stores the inputs,
   the computed and the applied amounts, and any override with its reason. It is written in the same
   transaction as the state change and the folio postings.
7. **Explainable amounts.** New nightly price snapshots store the tax rate, the mode, and the list rate.
   Invoices store the policy version, the numbering format, and a tax breakdown. Invoice numbers continue
   the existing per-property sequence.

## Alternatives considered

- **Policies on rate plans.** Rate plans would give finer control, but every rate plan would need its own
  migration, and staff would need to know which plan applies. Deferred until operators ask for it.
- **Resolve the policy at cancellation time.** Simpler, but it changes what the guest agreed to. Rejected.
- **Effective periods with explicit end dates and an exclusion constraint.** Equivalent for a linear
  timeline, but it would need updates to published rows (which must be immutable) to close periods.

## Consequences

- Rows created before 0008 have no historical tax rate or cutoff. They are pinned to the legacy version, and
  their `agreed_terms` are marked `backfilled`.
- Publishing is safe before sign-off because activation is separate. Operators can stage approved rules and
  enable them per property.
- Reports state their calculation version and date basis. Changes to a formula are visible to readers
  rather than silent.
