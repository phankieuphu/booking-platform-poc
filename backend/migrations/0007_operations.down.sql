DROP FUNCTION IF EXISTS app_outbox_backlog();
DROP FUNCTION IF EXISTS app_active_tenant_ids();
DROP FUNCTION IF EXISTS app_claim_outbox_events(integer, integer);
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS processed_events;
DROP TABLE IF EXISTS outbox_events;
