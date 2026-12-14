-- Platform and access: tenants, identities, roles, permissions, memberships, sessions, audit.

CREATE TABLE platform_settings (
  key         text PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_.]{1,63}$'),
  value       jsonb NOT NULL,
  updated_at  timestamptz NOT NULL DEFAULT now(),
  updated_by  uuid
);

CREATE TABLE tenants (
  id          uuid PRIMARY KEY,
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  legal_name  text NOT NULL DEFAULT '',
  slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
  branding    jsonb NOT NULL DEFAULT '{}'::jsonb,
  settings    jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Identities and sessions are global authentication records, not tenant-owned data.
CREATE TABLE identities (
  id                 uuid PRIMARY KEY,
  email              text NOT NULL CHECK (length(email) BETWEEN 3 AND 320),
  email_normalized   text NOT NULL UNIQUE,
  password_hash      text NOT NULL,
  full_name          text NOT NULL CHECK (length(full_name) BETWEEN 1 AND 200),
  is_platform_admin  boolean NOT NULL DEFAULT false,
  status             text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE permissions (
  code         text PRIMARY KEY,
  description  text NOT NULL
);

CREATE TABLE roles (
  tenant_id    uuid NOT NULL REFERENCES tenants(id),
  id           uuid PRIMARY KEY,
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  description  text NOT NULL DEFAULT '',
  is_system    boolean NOT NULL DEFAULT false,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, name)
);

CREATE TABLE role_permissions (
  tenant_id        uuid NOT NULL,
  role_id          uuid NOT NULL,
  permission_code  text NOT NULL REFERENCES permissions(code),
  PRIMARY KEY (role_id, permission_code),
  FOREIGN KEY (tenant_id, role_id) REFERENCES roles(tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE memberships (
  tenant_id    uuid NOT NULL REFERENCES tenants(id),
  id           uuid PRIMARY KEY,
  identity_id  uuid NOT NULL REFERENCES identities(id),
  status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, identity_id)
);
CREATE INDEX memberships_identity_idx ON memberships (identity_id);

-- A member's effective permissions are the union of its roles' permissions.
CREATE TABLE membership_roles (
  tenant_id      uuid NOT NULL,
  membership_id  uuid NOT NULL,
  role_id        uuid NOT NULL,
  PRIMARY KEY (membership_id, role_id),
  FOREIGN KEY (tenant_id, membership_id) REFERENCES memberships(tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, role_id) REFERENCES roles(tenant_id, id)
);
CREATE INDEX membership_roles_role_idx ON membership_roles (tenant_id, role_id);

CREATE TABLE sessions (
  id            uuid PRIMARY KEY,
  token_hash    bytea NOT NULL UNIQUE,
  identity_id   uuid NOT NULL REFERENCES identities(id),
  tenant_id     uuid REFERENCES tenants(id),
  kind          text NOT NULL CHECK (kind IN ('staff', 'platform')),
  csrf_token    text NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  expires_at    timestamptz NOT NULL,
  revoked_at    timestamptz
);
CREATE INDEX sessions_identity_idx ON sessions (identity_id);

CREATE TABLE audit_events (
  id                 uuid PRIMARY KEY,
  tenant_id          uuid REFERENCES tenants(id),
  property_id        uuid,
  actor_identity_id  uuid REFERENCES identities(id),
  action             text NOT NULL,
  target_type        text NOT NULL,
  target_id          text,
  reason             text,
  metadata           jsonb NOT NULL DEFAULT '{}'::jsonb,
  request_id         text,
  occurred_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_events_tenant_time_idx ON audit_events (tenant_id, occurred_at DESC, id DESC);
CREATE INDEX audit_events_time_idx ON audit_events (occurred_at DESC, id DESC);

-- Reference permission catalogue. Roles are bundles of these codes; code checks permissions, never role names.
INSERT INTO permissions (code, description) VALUES
  ('tenant.settings.read',  'View tenant branding and business settings'),
  ('tenant.settings.write', 'Edit tenant branding and business settings'),
  ('staff.read',            'View staff, roles, and property assignments'),
  ('staff.write',           'Create staff, edit roles, and assign properties'),
  ('properties.all',        'Access every property in the tenant without an explicit assignment'),
  ('property.write',        'Create properties and edit property settings'),
  ('rooms.read',            'View buildings, floors, room types, rooms, and rates'),
  ('rooms.write',           'Configure buildings, floors, room types, rooms, rate plans, and seasonal rules'),
  ('rooms.status.write',    'Update operational room status, maintenance, and out-of-service blocks'),
  ('reservations.read',     'View reservations, calendars, and availability'),
  ('reservations.write',    'Create, change, and cancel reservations'),
  ('reservations.checkin',  'Check in, transfer, check out, and mark no-shows'),
  ('discounts.apply',       'Apply discounts to reservations'),
  ('guests.read',           'View guest profiles'),
  ('guests.write',          'Create and edit guest profiles'),
  ('inventory.read',        'View materials, stock, and alerts'),
  ('inventory.write',       'Manage materials, suppliers, locations, departments, and record stock movements'),
  ('billing.read',          'View folios, invoices, payments, and receipts'),
  ('billing.collect',       'Post charges and credits, record payments, and issue invoices'),
  ('billing.refund',        'Refund captured payments'),
  ('reports.read',          'View operational dashboards and occupancy reports'),
  ('reports.financial',     'View revenue, ADR, RevPAR, and payment reports'),
  ('audit.read',            'View tenant audit history');

-- Row-level security.
ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_self_read ON tenants FOR SELECT TO hotel_app
  USING (id = app_current_tenant()
         OR id IN (SELECT m.tenant_id FROM memberships m
                   WHERE m.identity_id = app_current_identity() AND m.status = 'active'));
CREATE POLICY tenant_self_insert ON tenants FOR INSERT TO hotel_app WITH CHECK (id = app_current_tenant());
CREATE POLICY tenant_self_update ON tenants FOR UPDATE TO hotel_app
  USING (id = app_current_tenant()) WITH CHECK (id = app_current_tenant());
CREATE POLICY platform_read ON tenants FOR SELECT TO hotel_platform USING (true);

SELECT app_enable_tenant_rls('roles');
SELECT app_enable_tenant_rls('role_permissions');
SELECT app_enable_tenant_rls('membership_roles');

ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
-- An identity may list its own memberships across tenants (tenant picker); everything else is tenant-scoped.
CREATE POLICY membership_read ON memberships FOR SELECT TO hotel_app
  USING (tenant_id = app_current_tenant() OR identity_id = app_current_identity());
CREATE POLICY membership_insert ON memberships FOR INSERT TO hotel_app WITH CHECK (tenant_id = app_current_tenant());
CREATE POLICY membership_update ON memberships FOR UPDATE TO hotel_app
  USING (tenant_id = app_current_tenant()) WITH CHECK (tenant_id = app_current_tenant());
CREATE POLICY platform_read ON memberships FOR SELECT TO hotel_platform USING (true);

ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY audit_read ON audit_events FOR SELECT TO hotel_app USING (tenant_id = app_current_tenant());
CREATE POLICY audit_insert ON audit_events FOR INSERT TO hotel_app
  WITH CHECK (tenant_id = app_current_tenant() OR tenant_id IS NULL);
CREATE POLICY platform_read ON audit_events FOR SELECT TO hotel_platform USING (true);
CREATE POLICY platform_insert ON audit_events FOR INSERT TO hotel_platform WITH CHECK (tenant_id IS NULL);

-- Grants. Audit history is append-only for every runtime role.
GRANT SELECT ON platform_settings, permissions TO hotel_app;
GRANT SELECT, INSERT, UPDATE ON platform_settings TO hotel_platform;
GRANT SELECT, INSERT, UPDATE ON tenants, identities, sessions TO hotel_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON roles, role_permissions, memberships, membership_roles TO hotel_app;
GRANT SELECT, INSERT ON audit_events TO hotel_app, hotel_platform;
GRANT SELECT ON tenants, memberships, identities, permissions TO hotel_platform;
-- Platform staff counts read memberships only; roles stay private to the tenant.
GRANT SELECT, UPDATE ON sessions TO hotel_platform;

-- Number of tenants an identity belongs to. Lets a tenant decide whether editing a shared
-- identity's profile would affect another tenant, without exposing that tenant.
CREATE FUNCTION app_identity_membership_count(p_identity uuid) RETURNS integer
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT count(*)::int FROM memberships WHERE identity_id = p_identity
$$;
REVOKE ALL ON FUNCTION app_identity_membership_count(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_identity_membership_count(uuid) TO hotel_app;
