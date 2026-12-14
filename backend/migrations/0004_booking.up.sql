-- Guests, holds, reservations, physical room allocations, and nightly price snapshots.

CREATE TABLE guests (
  tenant_id            uuid NOT NULL REFERENCES tenants(id),
  id                   uuid PRIMARY KEY,
  created_property_id  uuid,
  first_name           text NOT NULL CHECK (length(first_name) BETWEEN 1 AND 100),
  last_name            text NOT NULL CHECK (length(last_name) BETWEEN 1 AND 100),
  email                text,
  email_normalized     text,
  phone                text,
  nationality          char(2),
  document_number      text,
  notes                text NOT NULL DEFAULT '',
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, created_property_id) REFERENCES properties(tenant_id, id)
);
CREATE INDEX guests_email_idx ON guests (tenant_id, email_normalized);
CREATE INDEX guests_name_idx ON guests (tenant_id, lower(last_name), lower(first_name), id);

CREATE TABLE guest_preferences (
  tenant_id   uuid NOT NULL,
  guest_id    uuid NOT NULL,
  key         text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{0,39}$'),
  value       text NOT NULL CHECK (length(value) <= 500),
  PRIMARY KEY (guest_id, key),
  FOREIGN KEY (tenant_id, guest_id) REFERENCES guests(tenant_id, id) ON DELETE CASCADE
);

-- A hold reserves physical rooms for a short time. Its quote is immutable once created.
CREATE TABLE holds (
  tenant_id       uuid NOT NULL,
  property_id     uuid NOT NULL,
  id              uuid PRIMARY KEY,
  token_hash      bytea NOT NULL UNIQUE,
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'consumed', 'expired', 'released')),
  arrival         date NOT NULL,
  departure       date NOT NULL,
  adults          integer NOT NULL CHECK (adults BETWEEN 1 AND 100),
  children        integer NOT NULL DEFAULT 0 CHECK (children BETWEEN 0 AND 100),
  currency        char(3) NOT NULL,
  quote           jsonb NOT NULL,
  total_minor     bigint NOT NULL CHECK (total_minor >= 0),
  expires_at      timestamptz NOT NULL,
  reservation_id  uuid,
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  CHECK (departure > arrival),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);
CREATE INDEX holds_active_expiry_idx ON holds (tenant_id, property_id, expires_at) WHERE status = 'active';

CREATE TABLE reservations (
  tenant_id             uuid NOT NULL,
  property_id           uuid NOT NULL,
  id                    uuid PRIMARY KEY,
  booking_reference     text NOT NULL UNIQUE,
  source                text NOT NULL CHECK (source IN ('direct_web', 'walk_in', 'phone', 'corporate', 'other')),
  status                text NOT NULL CHECK (status IN ('confirmed', 'checked_in', 'checked_out', 'cancelled', 'no_show')),
  payment_status        text NOT NULL DEFAULT 'unpaid'
                        CHECK (payment_status IN ('unpaid', 'partially_paid', 'paid', 'refunded')),
  arrival               date NOT NULL,
  departure             date NOT NULL,
  adults                integer NOT NULL CHECK (adults BETWEEN 1 AND 100),
  children              integer NOT NULL DEFAULT 0 CHECK (children BETWEEN 0 AND 100),
  primary_guest_id      uuid NOT NULL,
  currency              char(3) NOT NULL,
  room_total_minor      bigint NOT NULL DEFAULT 0,
  discount_total_minor  bigint NOT NULL DEFAULT 0,
  fee_total_minor       bigint NOT NULL DEFAULT 0,
  tax_total_minor       bigint NOT NULL DEFAULT 0,
  grand_total_minor     bigint NOT NULL DEFAULT 0,
  original_total_minor  bigint NOT NULL DEFAULT 0,
  discount              jsonb,
  notes                 text NOT NULL DEFAULT '',
  hold_id               uuid,
  cancel_reason         text,
  cancelled_at          timestamptz,
  checked_in_at         timestamptz,
  checked_out_at        timestamptz,
  no_show_at            timestamptz,
  created_by            uuid,
  created_at            timestamptz NOT NULL DEFAULT now(),
  updated_at            timestamptz NOT NULL DEFAULT now(),
  version               integer NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (hold_id),
  CHECK (departure > arrival),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, primary_guest_id) REFERENCES guests(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, hold_id) REFERENCES holds(tenant_id, property_id, id)
);
CREATE INDEX reservations_arrival_idx ON reservations (tenant_id, property_id, arrival, id);
CREATE INDEX reservations_departure_idx ON reservations (tenant_id, property_id, departure, id);
CREATE INDEX reservations_status_idx ON reservations (tenant_id, property_id, status, arrival);
CREATE INDEX reservations_guest_idx ON reservations (tenant_id, primary_guest_id);

CREATE TABLE reservation_guests (
  tenant_id       uuid NOT NULL,
  property_id     uuid NOT NULL,
  reservation_id  uuid NOT NULL,
  guest_id        uuid NOT NULL,
  is_primary      boolean NOT NULL DEFAULT false,
  PRIMARY KEY (reservation_id, guest_id),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, guest_id) REFERENCES guests(tenant_id, id)
);
CREATE INDEX reservation_guests_guest_idx ON reservation_guests (tenant_id, guest_id);

CREATE TABLE reservation_lines (
  tenant_id       uuid NOT NULL,
  property_id     uuid NOT NULL,
  id              uuid PRIMARY KEY,
  reservation_id  uuid NOT NULL,
  line_no         integer NOT NULL CHECK (line_no BETWEEN 1 AND 50),
  room_type_id    uuid NOT NULL,
  rate_plan_id    uuid,
  adults          integer NOT NULL CHECK (adults BETWEEN 1 AND 20),
  children        integer NOT NULL DEFAULT 0 CHECK (children BETWEEN 0 AND 20),
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'cancelled')),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (reservation_id, line_no),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, room_type_id) REFERENCES room_types(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, rate_plan_id) REFERENCES rate_plans(tenant_id, property_id, id)
);

-- Physical room allocation segments. Blocking statuses cannot overlap for the same room: this
-- exclusion constraint is the final guarantee that a room is never sold twice for the same night.
CREATE TABLE room_allocations (
  tenant_id            uuid NOT NULL,
  property_id          uuid NOT NULL,
  id                   uuid PRIMARY KEY,
  room_id              uuid NOT NULL,
  hold_id              uuid,
  reservation_id       uuid,
  reservation_line_id  uuid,
  line_no              integer NOT NULL,
  stay                 daterange NOT NULL CHECK (NOT isempty(stay) AND lower_inc(stay) AND NOT upper_inc(stay)
                                                 AND NOT lower_inf(stay) AND NOT upper_inf(stay)),
  status               text NOT NULL CHECK (status IN ('held', 'confirmed', 'in_house', 'completed', 'released')),
  release_reason       text,
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  CHECK (hold_id IS NOT NULL OR reservation_id IS NOT NULL),
  CHECK (status = 'held' OR status = 'released' OR reservation_id IS NOT NULL),
  FOREIGN KEY (tenant_id, property_id, room_id) REFERENCES rooms(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, hold_id) REFERENCES holds(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, reservation_line_id) REFERENCES reservation_lines(tenant_id, property_id, id),
  CONSTRAINT room_allocations_no_double_booking
    EXCLUDE USING gist (room_id WITH =, stay WITH &&) WHERE (status IN ('held', 'confirmed', 'in_house'))
);
CREATE INDEX room_allocations_property_stay_idx ON room_allocations USING gist (property_id, stay)
  WHERE status IN ('held', 'confirmed', 'in_house', 'completed');
CREATE INDEX room_allocations_reservation_idx ON room_allocations (tenant_id, reservation_id);
CREATE INDEX room_allocations_hold_idx ON room_allocations (tenant_id, hold_id) WHERE status = 'held';

-- Confirmed price per room line per night. Revisions are appended; superseded rows are retained.
CREATE TABLE nightly_prices (
  tenant_id            uuid NOT NULL,
  property_id          uuid NOT NULL,
  id                   uuid PRIMARY KEY,
  reservation_id       uuid NOT NULL,
  reservation_line_id  uuid NOT NULL,
  night                date NOT NULL,
  revision             integer NOT NULL DEFAULT 1,
  currency             char(3) NOT NULL,
  rate_minor           bigint NOT NULL CHECK (rate_minor >= 0),
  discount_minor       bigint NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
  tax_minor            bigint NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
  rate_source          text NOT NULL,
  superseded_at        timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  CHECK (discount_minor <= rate_minor),
  UNIQUE (reservation_line_id, night, revision),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, reservation_line_id) REFERENCES reservation_lines(tenant_id, property_id, id)
);
CREATE UNIQUE INDEX nightly_prices_current_idx ON nightly_prices (reservation_line_id, night) WHERE superseded_at IS NULL;
CREATE INDEX nightly_prices_reservation_idx ON nightly_prices (tenant_id, reservation_id);

SELECT app_enable_tenant_rls('guests');
SELECT app_enable_tenant_rls('guest_preferences');
SELECT app_enable_tenant_rls('holds');
SELECT app_enable_tenant_rls('reservations');
SELECT app_enable_tenant_rls('reservation_guests');
SELECT app_enable_tenant_rls('reservation_lines');
SELECT app_enable_tenant_rls('room_allocations');
SELECT app_enable_tenant_rls('nightly_prices');

GRANT SELECT, INSERT, UPDATE ON guests, holds, reservations, reservation_lines, room_allocations TO hotel_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON guest_preferences, reservation_guests TO hotel_app;
GRANT SELECT, INSERT, UPDATE (superseded_at) ON nightly_prices TO hotel_app;

-- Resolves a booking reference for the public lookup endpoint. The caller must still match the
-- guest email inside the tenant-scoped transaction before anything is returned.
CREATE FUNCTION app_resolve_booking_reference(p_reference text)
RETURNS TABLE (tenant_id uuid, property_id uuid, reservation_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT r.tenant_id, r.property_id, r.id FROM reservations r WHERE r.booking_reference = p_reference
$$;
REVOKE ALL ON FUNCTION app_resolve_booking_reference(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_resolve_booking_reference(text) TO hotel_app;
