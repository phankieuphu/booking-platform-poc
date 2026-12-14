-- Foundation: extensions, tenant-context helpers, and the RLS policy helper used by later migrations.
CREATE EXTENSION IF NOT EXISTS btree_gist;

REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO hotel_app, hotel_platform;

-- Transaction-local tenant context. The API and worker set these with set_config(..., true)
-- inside every transaction, so pooled connections never carry context between transactions.
CREATE FUNCTION app_current_tenant() RETURNS uuid
LANGUAGE sql STABLE PARALLEL SAFE AS $$
  SELECT nullif(current_setting('app.tenant_id', true), '')::uuid
$$;

CREATE FUNCTION app_current_identity() RETURNS uuid
LANGUAGE sql STABLE PARALLEL SAFE AS $$
  SELECT nullif(current_setting('app.identity_id', true), '')::uuid
$$;

-- Enables default-deny tenant isolation on a tenant-owned table for the runtime role. RLS is not
-- forced on the owner (hotel_migrator), which only runs migrations and SECURITY DEFINER lookups. Rows are visible and writable
-- only when tenant_id matches the transaction's tenant context. With no context, nothing matches.
CREATE FUNCTION app_enable_tenant_rls(tbl regclass) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
  EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', tbl);
  EXECUTE format(
    'CREATE POLICY tenant_isolation ON %s TO hotel_app USING (tenant_id = app_current_tenant()) WITH CHECK (tenant_id = app_current_tenant())',
    tbl);
END
$$;

GRANT EXECUTE ON FUNCTION app_current_tenant(), app_current_identity() TO hotel_app, hotel_platform;
