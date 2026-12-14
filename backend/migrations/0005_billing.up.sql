-- Billing: folios with immutable entries, invoices, payment operations, receipts, idempotency.
-- Money is stored as integer minor units with an explicit ISO 4217 currency.

CREATE TABLE folios (
  tenant_id       uuid NOT NULL,
  property_id     uuid NOT NULL,
  id              uuid PRIMARY KEY,
  reservation_id  uuid,
  guest_id        uuid,
  currency        char(3) NOT NULL,
  status          text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (reservation_id),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id),
  FOREIGN KEY (tenant_id, property_id, reservation_id) REFERENCES reservations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, guest_id) REFERENCES guests(tenant_id, id)
);

-- A payment or refund against a payment provider (or a manual tender such as cash).
-- provider_operation_id is stable across retries and globally unique.
CREATE TABLE payment_operations (
  tenant_id              uuid NOT NULL,
  property_id            uuid NOT NULL,
  id                     uuid PRIMARY KEY,
  folio_id               uuid NOT NULL,
  kind                   text NOT NULL CHECK (kind IN ('capture', 'refund')),
  method                 text NOT NULL CHECK (method IN ('cash', 'card_terminal', 'bank_transfer', 'simulated_online')),
  status                 text NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
  amount_minor           bigint NOT NULL CHECK (amount_minor > 0 AND amount_minor <= 9007199254740991),
  currency               char(3) NOT NULL,
  provider               text NOT NULL CHECK (provider IN ('manual', 'simulator')),
  provider_operation_id  text NOT NULL UNIQUE,
  provider_reference     text,
  simulator_token        text,
  original_payment_id    uuid,
  purpose                text NOT NULL DEFAULT 'payment' CHECK (purpose IN ('deposit', 'payment', 'refund')),
  reason                 text NOT NULL DEFAULT '',
  note                   text,
  failure_code           text,
  attempts               integer NOT NULL DEFAULT 0,
  requested_by           uuid,
  business_date          date NOT NULL,
  created_at             timestamptz NOT NULL DEFAULT now(),
  completed_at           timestamptz,
  UNIQUE (tenant_id, property_id, id),
  CHECK ((kind = 'refund') = (original_payment_id IS NOT NULL)),
  FOREIGN KEY (tenant_id, property_id, folio_id) REFERENCES folios(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, original_payment_id) REFERENCES payment_operations(tenant_id, property_id, id)
);
CREATE INDEX payment_operations_folio_idx ON payment_operations (tenant_id, folio_id, created_at);
CREATE INDEX payment_operations_pending_idx ON payment_operations (created_at) WHERE status = 'pending';
CREATE INDEX payment_operations_original_idx ON payment_operations (tenant_id, original_payment_id) WHERE kind = 'refund';

-- Immutable financial history. Corrections are new credit entries; nothing is updated or deleted.
CREATE TABLE folio_entries (
  tenant_id             uuid NOT NULL,
  property_id           uuid NOT NULL,
  id                    uuid PRIMARY KEY,
  folio_id              uuid NOT NULL,
  entry_type            text NOT NULL CHECK (entry_type IN ('charge', 'credit', 'payment', 'refund')),
  category              text NOT NULL CHECK (category IN ('room', 'fee', 'tax', 'other', 'payment')),
  credit_kind           text CHECK (credit_kind IN ('discount', 'adjustment', 'cancellation', 'no_show',
                                                    'early_departure', 'reprice')),
  applies_to_entry_id   uuid,
  payment_operation_id  uuid UNIQUE,
  reservation_line_id   uuid,
  nightly_price_id      uuid,
  amount_minor          bigint NOT NULL CHECK (amount_minor > 0 AND amount_minor <= 9007199254740991),
  currency              char(3) NOT NULL,
  business_date         date NOT NULL,
  description           text NOT NULL CHECK (length(description) BETWEEN 1 AND 300),
  posted_by             uuid,
  posted_at             timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  CHECK ((entry_type = 'credit') = (credit_kind IS NOT NULL)),
  CHECK ((entry_type = 'credit') = (applies_to_entry_id IS NOT NULL)),
  CHECK ((entry_type IN ('payment', 'refund')) = (payment_operation_id IS NOT NULL)),
  CHECK ((entry_type IN ('payment', 'refund')) = (category = 'payment')),
  FOREIGN KEY (tenant_id, property_id, folio_id) REFERENCES folios(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, applies_to_entry_id) REFERENCES folio_entries(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, payment_operation_id) REFERENCES payment_operations(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, reservation_line_id) REFERENCES reservation_lines(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, nightly_price_id) REFERENCES nightly_prices(tenant_id, property_id, id)
);
CREATE INDEX folio_entries_folio_idx ON folio_entries (tenant_id, folio_id, posted_at, id);
CREATE INDEX folio_entries_business_date_idx ON folio_entries (tenant_id, property_id, business_date, entry_type, category);
CREATE INDEX folio_entries_applies_idx ON folio_entries (tenant_id, applies_to_entry_id) WHERE applies_to_entry_id IS NOT NULL;

-- Per-property document numbering (invoice and receipt numbers), allocated under a row lock.
CREATE TABLE document_sequences (
  tenant_id    uuid NOT NULL,
  property_id  uuid NOT NULL,
  kind         text NOT NULL CHECK (kind IN ('invoice', 'receipt')),
  next_value   bigint NOT NULL DEFAULT 1 CHECK (next_value >= 1),
  PRIMARY KEY (property_id, kind),
  FOREIGN KEY (tenant_id, property_id) REFERENCES properties(tenant_id, id)
);

CREATE TABLE invoices (
  tenant_id       uuid NOT NULL,
  property_id     uuid NOT NULL,
  id              uuid PRIMARY KEY,
  folio_id        uuid NOT NULL,
  sequence        bigint NOT NULL,
  invoice_number  text NOT NULL,
  status          text NOT NULL DEFAULT 'issued' CHECK (status IN ('issued')),
  currency        char(3) NOT NULL,
  charges_minor   bigint NOT NULL,
  credits_minor   bigint NOT NULL,
  tax_minor       bigint NOT NULL,
  total_minor     bigint NOT NULL,
  paid_minor      bigint NOT NULL,
  balance_minor   bigint NOT NULL,
  bill_to         jsonb NOT NULL,
  footer_text     text,
  business_date   date NOT NULL,
  issued_by       uuid,
  issued_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, property_id, id),
  UNIQUE (property_id, sequence),
  UNIQUE (property_id, invoice_number),
  FOREIGN KEY (tenant_id, property_id, folio_id) REFERENCES folios(tenant_id, property_id, id)
);
CREATE INDEX invoices_folio_idx ON invoices (tenant_id, folio_id);

CREATE TABLE invoice_lines (
  tenant_id      uuid NOT NULL,
  property_id    uuid NOT NULL,
  invoice_id     uuid NOT NULL,
  id             uuid NOT NULL UNIQUE,
  line_no        integer NOT NULL,
  entry_id       uuid NOT NULL,
  entry_type     text NOT NULL,
  category       text NOT NULL,
  description    text NOT NULL,
  business_date  date NOT NULL,
  amount_minor   bigint NOT NULL,
  PRIMARY KEY (invoice_id, line_no),
  FOREIGN KEY (tenant_id, property_id, invoice_id) REFERENCES invoices(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, entry_id) REFERENCES folio_entries(tenant_id, property_id, id)
);

CREATE TABLE receipts (
  tenant_id             uuid NOT NULL,
  property_id           uuid NOT NULL,
  id                    uuid PRIMARY KEY,
  receipt_number        text NOT NULL,
  folio_id              uuid NOT NULL,
  payment_operation_id  uuid NOT NULL UNIQUE,
  kind                  text NOT NULL CHECK (kind IN ('payment', 'refund')),
  -- For refund receipts, the captured payment being refunded.
  payment_id            uuid NOT NULL,
  method                text NOT NULL,
  amount_minor          bigint NOT NULL,
  currency              char(3) NOT NULL,
  issued_at             timestamptz NOT NULL DEFAULT now(),
  UNIQUE (property_id, receipt_number),
  FOREIGN KEY (tenant_id, property_id, folio_id) REFERENCES folios(tenant_id, property_id, id),
  FOREIGN KEY (tenant_id, property_id, payment_operation_id) REFERENCES payment_operations(tenant_id, property_id, id)
);

-- Stored results for Idempotency-Key requests. Written in the same transaction as the operation.
CREATE TABLE idempotency_records (
  tenant_id        uuid NOT NULL REFERENCES tenants(id),
  id               uuid PRIMARY KEY,
  scope            text NOT NULL,
  key              text NOT NULL CHECK (length(key) BETWEEN 8 AND 200),
  fingerprint      bytea NOT NULL,
  response_status  integer NOT NULL,
  resource_type    text NOT NULL,
  resource_id      uuid NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, scope, key)
);

-- Stand-in for the external payment provider's ledger. Not tenant data: it models the provider
-- side, keyed by the stable provider operation ID that the platform sends on every retry.
CREATE TABLE simulator_operations (
  provider_operation_id  text PRIMARY KEY,
  kind                   text NOT NULL,
  amount_minor           bigint NOT NULL,
  currency               char(3) NOT NULL,
  token                  text NOT NULL,
  status                 text NOT NULL CHECK (status IN ('succeeded', 'declined', 'error', 'processing')),
  provider_reference     text NOT NULL,
  call_count             integer NOT NULL DEFAULT 1,
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now()
);

SELECT app_enable_tenant_rls('folios');
SELECT app_enable_tenant_rls('payment_operations');
SELECT app_enable_tenant_rls('folio_entries');
SELECT app_enable_tenant_rls('document_sequences');
SELECT app_enable_tenant_rls('invoices');
SELECT app_enable_tenant_rls('invoice_lines');
SELECT app_enable_tenant_rls('receipts');
SELECT app_enable_tenant_rls('idempotency_records');

GRANT SELECT, INSERT, UPDATE ON folios, payment_operations, document_sequences, idempotency_records TO hotel_app;
-- Posted financial history and issued documents are append-only for the runtime role.
GRANT SELECT, INSERT ON folio_entries, invoices, invoice_lines, receipts TO hotel_app;
GRANT SELECT, INSERT, UPDATE ON simulator_operations TO hotel_app;

-- Resolves a payment operation's tenant for the public checkout status endpoint. Only the status
-- is then read, inside a transaction scoped to that tenant.
CREATE FUNCTION app_resolve_payment_operation(p_id uuid)
RETURNS TABLE (tenant_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT o.tenant_id FROM payment_operations o WHERE o.id = p_id
$$;
REVOKE ALL ON FUNCTION app_resolve_payment_operation(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_resolve_payment_operation(uuid) TO hotel_app;
