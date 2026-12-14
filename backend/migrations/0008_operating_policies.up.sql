-- Configurable operating policies (ADR 0010): property-scoped policy versions with a legacy baseline,
-- publication history, per-property activation, pinned terms on holds and reservations, fee
-- assessments that post at most once, and the inputs needed to explain taxes and invoice numbers.

INSERT INTO permissions (code, description) VALUES
  ('policies.read',                'View operating policies, their history, and cancellation/no-show assessments'),
  ('policies.write',               'Create, edit, preview, and discard operating policy drafts'),
  ('policies.publish',             'Publish operating policy versions and switch per-property policy activation'),
  ('reservations.policy_override', 'Override cancellation and no-show fees or cutoffs with a recorded reason');

-- Existing tenants: only the Owner template receives the new codes. Other roles get them once the
-- permission matrix is approved (docs/policies/operating-policies.md) or when an owner edits roles.
INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, c.code
FROM roles r CROSS JOIN (VALUES ('policies.read'), ('policies.write'), ('policies.publish'), ('reservations.policy_override')) AS c(code)
WHERE r.is_system AND r.name = 'Owner'
ON CONFLICT DO NOTHING;

-- One row per property: the activation switch and the lock that serialises publication.
CREATE TABLE property_policy_settings (
  tenant_id    uuid NOT NULL,
  property_id  uuid PRIMARY KEY,
  enabled      boolean NOT NULL DEFAULT false,
  updated_by   uuid REFERENCES identities(id),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

-- Drafts are editable (revision-checked); published versions are immutable (trigger below). The
-- published versions of a property form a linear timeline ordered by effective_from (UTC).
CREATE TABLE policy_versions (
  tenant_id            uuid NOT NULL,
  property_id          uuid NOT NULL,
  id                   uuid PRIMARY KEY,
  version_no           integer CHECK (version_no >= 1),
  status               text NOT NULL CHECK (status IN ('draft', 'published')),
  is_legacy            boolean NOT NULL DEFAULT false,
  rules                jsonb NOT NULL CHECK (jsonb_typeof(rules) = 'object'),
  revision             integer NOT NULL DEFAULT 1 CHECK (revision >= 1),
  based_on_version_id  uuid,
  effective_from       timestamptz,
  published_at         timestamptz,
  published_by         uuid REFERENCES identities(id),
  publish_reason       text CHECK (publish_reason IS NULL OR length(publish_reason) BETWEEN 1 AND 500),
  sign_off_reference   text CHECK (sign_off_reference IS NULL OR length(sign_off_reference) BETWEEN 1 AND 200),
  created_by           uuid REFERENCES identities(id),
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, based_on_version_id) REFERENCES policy_versions(tenant_id, property_id, id),
  CONSTRAINT policy_versions_published_fields CHECK (
    (status = 'published') = (effective_from IS NOT NULL AND published_at IS NOT NULL AND version_no IS NOT NULL AND publish_reason IS NOT NULL)),
  CONSTRAINT policy_versions_legacy_published CHECK (NOT is_legacy OR status = 'published')
);
CREATE UNIQUE INDEX policy_versions_one_legacy_idx ON policy_versions (property_id) WHERE is_legacy;
CREATE UNIQUE INDEX policy_versions_one_draft_idx ON policy_versions (property_id) WHERE status = 'draft';
CREATE UNIQUE INDEX policy_versions_effective_idx ON policy_versions (property_id, effective_from) WHERE status = 'published';
CREATE UNIQUE INDEX policy_versions_number_idx ON policy_versions (property_id, version_no) WHERE version_no IS NOT NULL;

CREATE FUNCTION app_policy_versions_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status = 'published' THEN
    RAISE EXCEPTION 'published policy version % is immutable', OLD.id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'policy_versions_immutable';
  END IF;
  IF TG_OP = 'DELETE' THEN
    RETURN OLD;
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER policy_versions_immutable BEFORE UPDATE OR DELETE ON policy_versions
  FOR EACH ROW EXECUTE FUNCTION app_policy_versions_immutable();

-- Defence in depth for the linear timeline; the API also serialises publication by locking the
-- property's property_policy_settings row, so concurrent publications cannot interleave.
CREATE FUNCTION app_policy_versions_timeline() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = 'published' AND NOT NEW.is_legacy AND EXISTS (
       SELECT 1 FROM policy_versions o
       WHERE o.property_id = NEW.property_id AND o.status = 'published' AND o.id <> NEW.id
         AND o.effective_from >= NEW.effective_from) THEN
    RAISE EXCEPTION 'policy version % would not take effect after every existing publication', NEW.id
      USING ERRCODE = 'check_violation', CONSTRAINT = 'policy_versions_timeline';
  END IF;
  RETURN NEW;
END
$$;
CREATE TRIGGER policy_versions_timeline BEFORE INSERT OR UPDATE ON policy_versions
  FOR EACH ROW EXECUTE FUNCTION app_policy_versions_timeline();

-- Append-only publication and activation history.
CREATE TABLE policy_publications (
  tenant_id            uuid NOT NULL,
  property_id          uuid NOT NULL,
  id                   uuid PRIMARY KEY,
  action               text NOT NULL CHECK (action IN ('published', 'activation_enabled', 'activation_disabled')),
  version_id           uuid,
  previous_version_id  uuid,
  effective_from       timestamptz,
  reason               text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
  sign_off_reference   text,
  actor_id             uuid REFERENCES identities(id),
  occurred_at          timestamptz NOT NULL DEFAULT now(),
  CHECK ((action = 'published') = (version_id IS NOT NULL AND effective_from IS NOT NULL)),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, version_id) REFERENCES policy_versions(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, previous_version_id) REFERENCES policy_versions(tenant_id, property_id, id)
);
CREATE INDEX policy_publications_property_idx ON policy_publications (tenant_id, property_id, occurred_at DESC, id DESC);

-- Every property gets the legacy baseline (POC behaviour, reading live property settings) and its
-- settings row when it is created. Runs as the inserting role, so RLS still applies.
CREATE FUNCTION app_property_policy_bootstrap() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  v_id uuid := gen_random_uuid();
BEGIN
  INSERT INTO policy_versions (tenant_id, property_id, id, version_no, status, is_legacy, rules, effective_from,
                               published_at, publish_reason)
  VALUES (NEW.tenant_id, NEW.id, v_id, 1, 'published', true, '{"source": "property_settings"}'::jsonb,
          'epoch'::timestamptz, now(), 'Legacy baseline: POC defaults (ADR 0007)');
  INSERT INTO policy_publications (tenant_id, property_id, id, action, version_id, effective_from, reason)
  VALUES (NEW.tenant_id, NEW.id, gen_random_uuid(), 'published', v_id, 'epoch'::timestamptz, 'Legacy baseline: POC defaults (ADR 0007)');
  INSERT INTO property_policy_settings (tenant_id, property_id) VALUES (NEW.tenant_id, NEW.id);
  RETURN NEW;
END
$$;

INSERT INTO policy_versions (tenant_id, property_id, id, version_no, status, is_legacy, rules, effective_from, published_at, publish_reason)
SELECT p.tenant_id, p.id, gen_random_uuid(), 1, 'published', true, '{"source": "property_settings"}'::jsonb,
       'epoch'::timestamptz, now(), 'Legacy baseline: POC defaults (ADR 0007)'
FROM properties p;
INSERT INTO policy_publications (tenant_id, property_id, id, action, version_id, effective_from, reason, occurred_at)
SELECT tenant_id, property_id, gen_random_uuid(), 'published', id, effective_from, publish_reason, published_at
FROM policy_versions WHERE is_legacy;
INSERT INTO property_policy_settings (tenant_id, property_id) SELECT tenant_id, id FROM properties;

CREATE TRIGGER properties_policy_bootstrap AFTER INSERT ON properties
  FOR EACH ROW EXECUTE FUNCTION app_property_policy_bootstrap();

-- Pin holds and reservations. Existing rows are pinned to their property's legacy version; their
-- agreed terms are reconstructed from current property settings and flagged as backfilled because
-- the POC did not record the terms in force at booking time.
ALTER TABLE holds ADD COLUMN policy_version_id uuid;
UPDATE holds h SET policy_version_id = v.id FROM policy_versions v WHERE v.property_id = h.property_id AND v.is_legacy;
ALTER TABLE holds ALTER COLUMN policy_version_id SET NOT NULL,
  ADD FOREIGN KEY (tenant_id, property_id, policy_version_id) REFERENCES policy_versions(tenant_id, property_id, id);

ALTER TABLE reservations ADD COLUMN policy_version_id uuid, ADD COLUMN agreed_terms jsonb;
UPDATE reservations r SET policy_version_id = v.id,
  agreed_terms = jsonb_build_object(
    'policyVersionId', v.id, 'versionNo', 1, 'legacy', true, 'backfilled', true, 'timeZone', p.timezone,
    'tax', jsonb_build_object('mode', 'exclusive', 'rateBps', p.tax_rate_bps, 'rounding', 'per_night_half_away_from_zero'),
    'cancellation', jsonb_build_object('cutoff', NULL, 'feeBeforeCutoff', jsonb_build_object('kind', 'none'),
                                       'feeAfterCutoff', jsonb_build_object('kind', 'none')),
    'noShow', jsonb_build_object('earliestLocalTime', to_char(p.no_show_cutoff_time, 'HH24:MI'),
                                 'fee', jsonb_build_object('kind', 'first_night')))
FROM policy_versions v JOIN properties p ON p.id = v.property_id
WHERE v.property_id = r.property_id AND v.is_legacy;
ALTER TABLE reservations ALTER COLUMN policy_version_id SET NOT NULL,
  ALTER COLUMN agreed_terms SET NOT NULL,
  ADD CONSTRAINT reservations_agreed_terms_object CHECK (jsonb_typeof(agreed_terms) = 'object'),
  ADD FOREIGN KEY (tenant_id, property_id, policy_version_id) REFERENCES policy_versions(tenant_id, property_id, id);
CREATE INDEX reservations_policy_version_idx ON reservations (tenant_id, policy_version_id);

-- Inputs that explain each nightly tax amount. NULL on rows written before 0008 (not recorded).
ALTER TABLE nightly_prices
  ADD COLUMN tax_rate_bps integer CHECK (tax_rate_bps BETWEEN 0 AND 10000),
  ADD COLUMN tax_mode text CHECK (tax_mode IN ('exclusive', 'inclusive')),
  ADD COLUMN list_rate_minor bigint CHECK (list_rate_minor >= 0),
  ADD CONSTRAINT nightly_prices_tax_inputs CHECK ((tax_rate_bps IS NULL) = (tax_mode IS NULL));

-- Cancellation and no-show fees: one assessment per reservation and event, written with the state
-- transition. applied_minor never exceeds the policy amount; overrides require a reason.
CREATE TABLE reservation_fee_assessments (
  tenant_id          uuid NOT NULL,
  property_id        uuid NOT NULL,
  id                 uuid PRIMARY KEY,
  reservation_id     uuid NOT NULL,
  kind               text NOT NULL CHECK (kind IN ('cancellation', 'no_show')),
  policy_version_id  uuid NOT NULL,
  fee_rule           jsonb NOT NULL,
  method             text NOT NULL CHECK (method IN ('none', 'retained_nights', 'fee_charge')),
  cutoff_at          timestamptz,
  before_cutoff      boolean,
  evaluated_at       timestamptz NOT NULL,
  computed_minor     bigint NOT NULL CHECK (computed_minor >= 0),
  applied_minor      bigint NOT NULL CHECK (applied_minor >= 0),
  currency           char(3) NOT NULL,
  fee_overridden     boolean NOT NULL DEFAULT false,
  cutoff_overridden  boolean NOT NULL DEFAULT false,
  override_reason    text,
  fee_entry_id       uuid,
  inputs             jsonb NOT NULL DEFAULT '{}'::jsonb,
  assessed_by        uuid REFERENCES identities(id),
  created_at         timestamptz NOT NULL DEFAULT now(),
  UNIQUE (reservation_id, kind),
  CHECK (applied_minor <= computed_minor),
  CHECK (NOT (fee_overridden OR cutoff_overridden) OR length(override_reason) BETWEEN 1 AND 500),
  CHECK ((fee_entry_id IS NOT NULL) = (method = 'fee_charge' AND applied_minor > 0)),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, policy_version_id) REFERENCES policy_versions(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, fee_entry_id) REFERENCES folio_entries(tenant_id, property_id, id)
);

-- Issued invoices record the policy version, numbering format, and tax breakdown in force at issue.
-- NULL on invoices issued before 0008, which keep their original snapshot untouched.
ALTER TABLE invoices
  ADD COLUMN policy_version_id uuid,
  ADD COLUMN numbering jsonb,
  ADD COLUMN tax_breakdown jsonb,
  ADD FOREIGN KEY (tenant_id, property_id, policy_version_id) REFERENCES policy_versions(tenant_id, property_id, id);

SELECT app_enable_tenant_rls('property_policy_settings');
SELECT app_enable_tenant_rls('policy_versions');
SELECT app_enable_tenant_rls('policy_publications');
SELECT app_enable_tenant_rls('reservation_fee_assessments');

GRANT SELECT, INSERT, UPDATE ON property_policy_settings TO hotel_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON policy_versions TO hotel_app;
GRANT SELECT, INSERT ON policy_publications, reservation_fee_assessments TO hotel_app;
