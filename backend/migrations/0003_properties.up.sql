-- Properties and rooms. Property-owned rows carry (tenant_id, property_id) and reference their parents
-- through composite keys, so a row can never point at another tenant's or another property's record.

CREATE TABLE properties (
  tenant_id            uuid NOT NULL REFERENCES tenants(id),
  id                   uuid PRIMARY KEY,
  name                 text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  slug                 text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
  status               text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'archived')),
  timezone             text NOT NULL,
  currency             char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
  description          text NOT NULL DEFAULT '',
  address              text NOT NULL DEFAULT '',
  contact_email        text,
  contact_phone        text,
  amenities            text[] NOT NULL DEFAULT '{}',
  check_in_time        time NOT NULL DEFAULT '15:00',
  check_out_time       time NOT NULL DEFAULT '11:00',
  arrival_cutoff_time  time NOT NULL DEFAULT '22:00',
  no_show_cutoff_time  time NOT NULL DEFAULT '23:00',
  hold_minutes         integer NOT NULL DEFAULT 10 CHECK (hold_minutes BETWEEN 1 AND 60),
  tax_rate_bps         integer NOT NULL DEFAULT 0 CHECK (tax_rate_bps BETWEEN 0 AND 10000),
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id)
);
CREATE INDEX properties_tenant_name_idx ON properties (tenant_id, name, id);

-- Staff assignment is separate from tenant membership.
CREATE TABLE property_assignments (
  tenant_id      uuid NOT NULL,
  membership_id  uuid NOT NULL,
  property_id    uuid NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (membership_id, property_id),
  FOREIGN KEY (tenant_id, membership_id) REFERENCES memberships(tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);
CREATE INDEX property_assignments_property_idx ON property_assignments (tenant_id, property_id);

CREATE TABLE buildings (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  code         text NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{0,15}$'),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, code),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

CREATE TABLE floors (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  building_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  level        integer NOT NULL CHECK (level BETWEEN -10 AND 300),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (building_id, level),
  FOREIGN KEY (tenant_id, property_id, building_id) REFERENCES buildings(tenant_id, property_id, id)
);

CREATE TABLE room_types (
  tenant_id        uuid NOT NULL,
  property_id      uuid NOT NULL,
  id               uuid PRIMARY KEY,
  code             text NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{0,15}$'),
  name             text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  description      text NOT NULL DEFAULT '',
  max_adults       integer NOT NULL CHECK (max_adults BETWEEN 1 AND 20),
  max_children     integer NOT NULL DEFAULT 0 CHECK (max_children BETWEEN 0 AND 20),
  max_occupancy    integer NOT NULL CHECK (max_occupancy BETWEEN 1 AND 40),
  base_rate_minor  bigint NOT NULL CHECK (base_rate_minor BETWEEN 0 AND 100000000000),
  amenities        text[] NOT NULL DEFAULT '{}',
  is_published     boolean NOT NULL DEFAULT true,
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, code),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

CREATE TABLE rooms (
  tenant_id            uuid NOT NULL,
  property_id          uuid NOT NULL,
  id                   uuid PRIMARY KEY,
  room_type_id         uuid NOT NULL,
  building_id          uuid,
  floor_id             uuid,
  number               text NOT NULL CHECK (length(number) BETWEEN 1 AND 20),
  housekeeping_status  text NOT NULL DEFAULT 'clean'
                       CHECK (housekeeping_status IN ('clean', 'dirty', 'cleaning', 'inspected')),
  is_active            boolean NOT NULL DEFAULT true,
  notes                text NOT NULL DEFAULT '',
  created_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, number),
  FOREIGN KEY (tenant_id, property_id, room_type_id) REFERENCES room_types(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, building_id) REFERENCES buildings(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, floor_id) REFERENCES floors(tenant_id, property_id, id)
);
CREATE INDEX rooms_type_idx ON rooms (tenant_id, property_id, room_type_id, id);

-- Sellability: maintenance and out-of-service intervals. Half-open daterange [from, to).
CREATE TABLE room_blocks (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  room_id      uuid NOT NULL,
  kind         text NOT NULL CHECK (kind IN ('maintenance', 'out_of_service')),
  during       daterange NOT NULL CHECK (NOT isempty(during) AND lower_inc(during) AND NOT upper_inc(during)
                                         AND NOT lower_inf(during) AND NOT upper_inf(during)),
  reason       text NOT NULL DEFAULT '',
  status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
  created_by   uuid,
  created_at   timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, property_id, room_id) REFERENCES rooms(tenant_id, property_id, id),
  CONSTRAINT room_blocks_no_overlap EXCLUDE USING gist (room_id WITH =, during WITH &&) WHERE (status = 'active')
);
CREATE INDEX room_blocks_property_idx ON room_blocks USING gist (property_id, during) WHERE status = 'active';

-- Operational state history (housekeeping changes, blocks, occupancy transitions).
CREATE TABLE room_state_history (
  tenant_id     uuid NOT NULL,
  property_id   uuid NOT NULL,
  id            uuid PRIMARY KEY,
  room_id       uuid NOT NULL,
  change_type   text NOT NULL CHECK (change_type IN ('housekeeping', 'block', 'occupancy')),
  from_value    text,
  to_value      text,
  reason        text NOT NULL DEFAULT '',
  actor_id      uuid,
  occurred_at   timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, property_id, room_id) REFERENCES rooms(tenant_id, property_id, id)
);
CREATE INDEX room_state_history_room_idx ON room_state_history (tenant_id, room_id, occurred_at DESC);

CREATE TABLE rate_plans (
  tenant_id           uuid NOT NULL,
  property_id         uuid NOT NULL,
  id                  uuid PRIMARY KEY,
  room_type_id        uuid NOT NULL,
  code                text NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{0,23}$'),
  name                text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  nightly_rate_minor  bigint NOT NULL CHECK (nightly_rate_minor BETWEEN 0 AND 100000000000),
  is_public           boolean NOT NULL DEFAULT true,
  refundable          boolean NOT NULL DEFAULT true,
  is_active           boolean NOT NULL DEFAULT true,
  created_at          timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, code),
  FOREIGN KEY (tenant_id, property_id, room_type_id) REFERENCES room_types(tenant_id, property_id, id)
);

-- Seasonal adjustments. days_of_week is a bitmask with bit (ISO day - 1): Monday = 1, Sunday = 64.
CREATE TABLE seasonal_rules (
  tenant_id         uuid NOT NULL,
  property_id       uuid NOT NULL,
  id                uuid PRIMARY KEY,
  name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  room_type_id      uuid,
  rate_plan_id      uuid,
  during            daterange NOT NULL CHECK (NOT isempty(during) AND lower_inc(during) AND NOT upper_inc(during)
                                              AND NOT lower_inf(during) AND NOT upper_inf(during)),
  days_of_week      integer NOT NULL DEFAULT 127 CHECK (days_of_week BETWEEN 1 AND 127),
  adjustment_kind   text NOT NULL CHECK (adjustment_kind IN ('percent', 'amount', 'override')),
  adjustment_value  bigint NOT NULL CHECK (adjustment_value BETWEEN -100000000000 AND 100000000000),
  priority          integer NOT NULL DEFAULT 0,
  is_active         boolean NOT NULL DEFAULT true,
  created_at        timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, room_type_id) REFERENCES room_types(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, rate_plan_id) REFERENCES rate_plans(tenant_id, property_id, id),
  CHECK (adjustment_kind <> 'percent' OR adjustment_value BETWEEN -10000 AND 100000),
  CHECK (adjustment_kind <> 'override' OR adjustment_value >= 0)
);
CREATE INDEX seasonal_rules_property_idx ON seasonal_rules USING gist (property_id, during) WHERE is_active;

SELECT app_enable_tenant_rls('properties');
SELECT app_enable_tenant_rls('property_assignments');
SELECT app_enable_tenant_rls('buildings');
SELECT app_enable_tenant_rls('floors');
SELECT app_enable_tenant_rls('room_types');
SELECT app_enable_tenant_rls('rooms');
SELECT app_enable_tenant_rls('room_blocks');
SELECT app_enable_tenant_rls('room_state_history');
SELECT app_enable_tenant_rls('rate_plans');
SELECT app_enable_tenant_rls('seasonal_rules');
CREATE POLICY platform_read ON properties FOR SELECT TO hotel_platform USING (true);
CREATE POLICY platform_read ON rooms FOR SELECT TO hotel_platform USING (true);

GRANT SELECT, INSERT, UPDATE ON properties, buildings, floors, room_types, rooms, room_blocks,
  rate_plans, seasonal_rules TO hotel_app;
GRANT SELECT, INSERT, DELETE ON property_assignments TO hotel_app;
GRANT DELETE ON buildings, floors, room_types, rooms, rate_plans, seasonal_rules TO hotel_app;
GRANT SELECT, INSERT ON room_state_history TO hotel_app;
GRANT SELECT ON properties, rooms TO hotel_platform;

-- Public catalogue resolution. Runs as the definer so an anonymous request can turn a published slug
-- into the tenant context it then uses for every subsequent, RLS-checked query.
CREATE FUNCTION app_resolve_public_property(p_slug text)
RETURNS TABLE (tenant_id uuid, property_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT p.tenant_id, p.id
  FROM properties p JOIN tenants t ON t.id = p.tenant_id
  WHERE p.slug = p_slug AND p.status = 'published' AND t.status = 'active'
$$;
REVOKE ALL ON FUNCTION app_resolve_public_property(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_resolve_public_property(text) TO hotel_app;
