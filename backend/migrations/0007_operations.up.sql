-- Transactional outbox, job processing records, and the notification sink used by workers.

CREATE TABLE outbox_events (
  tenant_id       uuid NOT NULL REFERENCES tenants(id),
  id              uuid PRIMARY KEY,
  event_type      text NOT NULL,
  aggregate_type  text NOT NULL,
  aggregate_id    uuid NOT NULL,
  payload         jsonb NOT NULL DEFAULT '{}'::jsonb,
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'done', 'dead')),
  attempts        integer NOT NULL DEFAULT 0,
  max_attempts    integer NOT NULL DEFAULT 8 CHECK (max_attempts BETWEEN 1 AND 50),
  available_at    timestamptz NOT NULL DEFAULT now(),
  locked_until    timestamptz,
  last_error      text,
  created_at      timestamptz NOT NULL DEFAULT now(),
  processed_at    timestamptz
);
CREATE INDEX outbox_events_pending_idx ON outbox_events (available_at) WHERE status IN ('pending', 'processing');
CREATE INDEX outbox_events_aggregate_idx ON outbox_events (tenant_id, aggregate_type, aggregate_id);

-- One row per (event, handler) once a handler's side effects are committed. Handlers check and
-- insert this row in the same transaction as their side effects, making redelivery harmless.
CREATE TABLE processed_events (
  tenant_id     uuid NOT NULL REFERENCES tenants(id),
  event_id      uuid NOT NULL,
  handler       text NOT NULL,
  processed_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (event_id, handler)
);

-- Outbound notification records (stand-in for email delivery in the POC).
CREATE TABLE notifications (
  tenant_id    uuid NOT NULL REFERENCES tenants(id),
  id           uuid PRIMARY KEY,
  event_id     uuid NOT NULL,
  kind         text NOT NULL,
  recipient    text,
  subject      text NOT NULL,
  payload      jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (event_id, kind)
);
CREATE INDEX notifications_tenant_idx ON notifications (tenant_id, created_at DESC);

SELECT app_enable_tenant_rls('outbox_events');
SELECT app_enable_tenant_rls('processed_events');
SELECT app_enable_tenant_rls('notifications');

GRANT SELECT, INSERT, UPDATE ON outbox_events TO hotel_app;
GRANT SELECT, INSERT ON processed_events, notifications TO hotel_app;

-- Worker entry points. They return only identifiers and the owning tenant; all processing then
-- happens inside a transaction scoped to that tenant, under RLS.
CREATE FUNCTION app_claim_outbox_events(p_limit integer, p_lease_seconds integer)
RETURNS TABLE (id uuid, tenant_id uuid, event_type text, attempts integer, max_attempts integer)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = public AS $$
  UPDATE outbox_events o
     SET status = 'processing',
         attempts = o.attempts + 1,
         locked_until = now() + make_interval(secs => p_lease_seconds)
   WHERE o.id IN (
     SELECT c.id FROM outbox_events c
      WHERE (c.status = 'pending' AND c.available_at <= now())
         OR (c.status = 'processing' AND c.locked_until < now())
      ORDER BY c.available_at, c.id
      LIMIT least(greatest(p_limit, 1), 100)
      FOR UPDATE SKIP LOCKED)
  RETURNING o.id, o.tenant_id, o.event_type, o.attempts, o.max_attempts
$$;

CREATE FUNCTION app_active_tenant_ids()
RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT id FROM tenants WHERE status = 'active' ORDER BY id
$$;

CREATE FUNCTION app_outbox_backlog()
RETURNS TABLE (pending bigint, dead bigint, oldest_pending timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT count(*) FILTER (WHERE status IN ('pending', 'processing')),
         count(*) FILTER (WHERE status = 'dead'),
         min(created_at) FILTER (WHERE status IN ('pending', 'processing'))
  FROM outbox_events
$$;

REVOKE ALL ON FUNCTION app_claim_outbox_events(integer, integer), app_active_tenant_ids(), app_outbox_backlog() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_claim_outbox_events(integer, integer), app_active_tenant_ids(), app_outbox_backlog() TO hotel_app;
GRANT EXECUTE ON FUNCTION app_outbox_backlog() TO hotel_platform;
