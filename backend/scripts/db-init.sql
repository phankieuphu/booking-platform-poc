-- Cluster bootstrap executed once by a PostgreSQL superuser (Compose init or test harness).
-- Creates the three login roles used by the platform. Passwords are supplied by psql variables
-- (:migrator_password, :app_password, :platform_password). Re-running is safe.
--
--   hotel_migrator  owns the schema and runs migrations. Never used by running services.
--   hotel_app       runtime role for API and worker. Not an owner, NOBYPASSRLS, RLS applies.
--   hotel_platform  platform-administration path. Read access to tenant directory data via
--                   explicit RLS policies only; audited by the API.

SELECT 'CREATE ROLE hotel_migrator LOGIN'
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'hotel_migrator') \gexec
SELECT 'CREATE ROLE hotel_app LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE'
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'hotel_app') \gexec
SELECT 'CREATE ROLE hotel_platform LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE'
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'hotel_platform') \gexec

ALTER ROLE hotel_migrator PASSWORD :'migrator_password';
ALTER ROLE hotel_app PASSWORD :'app_password';
ALTER ROLE hotel_platform PASSWORD :'platform_password';
ALTER ROLE hotel_app NOBYPASSRLS;
ALTER ROLE hotel_platform NOBYPASSRLS;
