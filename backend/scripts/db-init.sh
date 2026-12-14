#!/bin/sh
# Postgres container bootstrap: creates the migration/runtime/platform roles and the database.
set -e
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres \
  -v migrator_password="$HOTEL_MIGRATOR_PASSWORD" -v app_password="$HOTEL_APP_PASSWORD" \
  -v platform_password="$HOTEL_PLATFORM_PASSWORD" -f /docker-entrypoint-initdb.d/db-init.sql.inc
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres -c "CREATE DATABASE hotel OWNER hotel_migrator"
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d hotel -c "CREATE EXTENSION IF NOT EXISTS btree_gist"
