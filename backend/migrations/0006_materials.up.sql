-- Materials and stock. Quantities are stored in each material's base unit as numeric with an
-- explicit precision; the material's decimal_places bounds the scale accepted by the API.

CREATE TABLE units (
  tenant_id  uuid NOT NULL REFERENCES tenants(id),
  id         uuid PRIMARY KEY,
  code       text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,15}$'),
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, code)
);

CREATE TABLE material_categories (
  tenant_id  uuid NOT NULL REFERENCES tenants(id),
  id         uuid PRIMARY KEY,
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, name)
);

CREATE TABLE suppliers (
  tenant_id      uuid NOT NULL REFERENCES tenants(id),
  id             uuid PRIMARY KEY,
  name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  contact_email  text,
  contact_phone  text,
  lead_time_days integer CHECK (lead_time_days BETWEEN 0 AND 365),
  notes          text NOT NULL DEFAULT '',
  is_active      boolean NOT NULL DEFAULT true,
  created_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, name)
);

CREATE TABLE materials (
  tenant_id            uuid NOT NULL REFERENCES tenants(id),
  id                   uuid PRIMARY KEY,
  sku                  text NOT NULL CHECK (sku ~ '^[A-Z0-9][A-Z0-9_-]{0,31}$'),
  name                 text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  category_id          uuid,
  unit_id              uuid NOT NULL,
  decimal_places       integer NOT NULL DEFAULT 0 CHECK (decimal_places BETWEEN 0 AND 6),
  default_supplier_id  uuid,
  tracks_lots          boolean NOT NULL DEFAULT false,
  is_active            boolean NOT NULL DEFAULT true,
  created_at           timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, sku),
  FOREIGN KEY (tenant_id, category_id) REFERENCES material_categories(tenant_id, id),
  FOREIGN KEY (tenant_id, unit_id) REFERENCES units(tenant_id, id),
  FOREIGN KEY (tenant_id, default_supplier_id) REFERENCES suppliers(tenant_id, id)
);

CREATE TABLE departments (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  code         text NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{0,15}$'),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, code),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

CREATE TABLE storage_locations (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  code         text NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9_-]{0,15}$'),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, code),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

CREATE TABLE material_lots (
  tenant_id    uuid NOT NULL,
  id           uuid PRIMARY KEY,
  material_id  uuid NOT NULL,
  lot_code     text NOT NULL CHECK (length(lot_code) BETWEEN 1 AND 60),
  expiry_date  date,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (material_id, lot_code),
  FOREIGN KEY (tenant_id, material_id) REFERENCES materials(tenant_id, id)
);

CREATE TABLE stock_balances (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  id           uuid PRIMARY KEY,
  location_id  uuid NOT NULL,
  material_id  uuid NOT NULL,
  lot_id       uuid,
  quantity     numeric(20, 6) NOT NULL DEFAULT 0,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT stock_balances_nonnegative CHECK (quantity >= 0),
  UNIQUE NULLS NOT DISTINCT (location_id, material_id, lot_id),
  FOREIGN KEY (tenant_id, property_id, location_id) REFERENCES storage_locations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, material_id) REFERENCES materials(tenant_id, id),
  FOREIGN KEY (tenant_id, lot_id) REFERENCES material_lots(tenant_id, id)
);
CREATE INDEX stock_balances_material_idx ON stock_balances (tenant_id, property_id, material_id);

-- Append-only stock ledger. A transfer is two rows sharing movement_group_id.
CREATE TABLE stock_movements (
  tenant_id          uuid NOT NULL,
  property_id        uuid NOT NULL,
  id                 uuid PRIMARY KEY,
  movement_group_id  uuid NOT NULL,
  movement_type      text NOT NULL CHECK (movement_type IN ('receipt', 'consumption', 'transfer_out', 'transfer_in',
                                                           'adjustment_in', 'adjustment_out', 'waste')),
  material_id        uuid NOT NULL,
  location_id        uuid NOT NULL,
  lot_id             uuid,
  quantity           numeric(20, 6) NOT NULL CHECK (quantity > 0),
  direction          smallint NOT NULL CHECK (direction IN (-1, 1)),
  balance_after      numeric(20, 6) NOT NULL CHECK (balance_after >= 0),
  department_id      uuid,
  room_id            uuid,
  supplier_id        uuid,
  unit_cost_minor    bigint CHECK (unit_cost_minor >= 0),
  reason             text NOT NULL DEFAULT '',
  business_date      date NOT NULL,
  actor_id           uuid,
  occurred_at        timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, property_id, location_id) REFERENCES storage_locations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, material_id) REFERENCES materials(tenant_id, id),
  FOREIGN KEY (tenant_id, lot_id) REFERENCES material_lots(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, department_id) REFERENCES departments(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, room_id) REFERENCES rooms(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, supplier_id) REFERENCES suppliers(tenant_id, id)
);
CREATE INDEX stock_movements_time_idx ON stock_movements (tenant_id, property_id, occurred_at DESC, id DESC);
CREATE INDEX stock_movements_material_idx ON stock_movements (tenant_id, property_id, material_id, occurred_at DESC);
CREATE INDEX stock_movements_date_idx ON stock_movements (tenant_id, property_id, business_date);

CREATE TABLE stock_thresholds (
  tenant_id     uuid NOT NULL,
  property_id   uuid NOT NULL,
  material_id   uuid NOT NULL,
  min_quantity  numeric(20, 6) NOT NULL CHECK (min_quantity >= 0),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (property_id, material_id),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, material_id) REFERENCES materials(tenant_id, id)
);

SELECT app_enable_tenant_rls('units');
SELECT app_enable_tenant_rls('material_categories');
SELECT app_enable_tenant_rls('suppliers');
SELECT app_enable_tenant_rls('materials');
SELECT app_enable_tenant_rls('departments');
SELECT app_enable_tenant_rls('storage_locations');
SELECT app_enable_tenant_rls('material_lots');
SELECT app_enable_tenant_rls('stock_balances');
SELECT app_enable_tenant_rls('stock_movements');
SELECT app_enable_tenant_rls('stock_thresholds');

GRANT SELECT, INSERT, UPDATE ON units, material_categories, suppliers, materials, departments,
  storage_locations, material_lots, stock_balances, stock_thresholds TO hotel_app;
GRANT SELECT, INSERT ON stock_movements TO hotel_app;
