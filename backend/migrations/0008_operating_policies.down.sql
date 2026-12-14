-- Reverts 0008. Issued invoices, posted entries, and nightly prices keep their original columns;
-- only the policy explanation columns added by 0008 are dropped.
DROP TRIGGER IF EXISTS properties_policy_bootstrap ON properties;
DROP FUNCTION IF EXISTS app_property_policy_bootstrap();

ALTER TABLE invoices DROP COLUMN IF EXISTS tax_breakdown, DROP COLUMN IF EXISTS numbering, DROP COLUMN IF EXISTS policy_version_id;
DROP TABLE IF EXISTS reservation_fee_assessments;
ALTER TABLE nightly_prices DROP CONSTRAINT IF EXISTS nightly_prices_tax_inputs,
  DROP COLUMN IF EXISTS list_rate_minor, DROP COLUMN IF EXISTS tax_mode, DROP COLUMN IF EXISTS tax_rate_bps;
DROP INDEX IF EXISTS reservations_policy_version_idx;
ALTER TABLE reservations DROP CONSTRAINT IF EXISTS reservations_agreed_terms_object,
  DROP COLUMN IF EXISTS agreed_terms, DROP COLUMN IF EXISTS policy_version_id;
ALTER TABLE holds DROP COLUMN IF EXISTS policy_version_id;

DROP TABLE IF EXISTS policy_publications;
DROP TABLE IF EXISTS policy_versions;
DROP FUNCTION IF EXISTS app_policy_versions_timeline();
DROP FUNCTION IF EXISTS app_policy_versions_immutable();
DROP TABLE IF EXISTS property_policy_settings;

DELETE FROM role_permissions WHERE permission_code IN ('policies.read', 'policies.write', 'policies.publish', 'reservations.policy_override');
DELETE FROM permissions WHERE code IN ('policies.read', 'policies.write', 'policies.publish', 'reservations.policy_override');
