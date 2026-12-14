DROP FUNCTION IF EXISTS app_enable_tenant_rls(regclass);
DROP FUNCTION IF EXISTS app_current_identity();
DROP FUNCTION IF EXISTS app_current_tenant();
REVOKE USAGE ON SCHEMA public FROM hotel_app, hotel_platform;
-- btree_gist is left installed; it is harmless and may be shared.
GRANT USAGE ON SCHEMA public TO PUBLIC;
