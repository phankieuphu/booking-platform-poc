// Package db owns connection pools and transaction scoping. Every tenant-owned query runs inside a
// transaction whose tenant context is set with set_config(..., is_local => true), so the context
// ends with the transaction and can never leak to the next borrower of a pooled connection.
package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DB groups the runtime pools. App uses the hotel_app role; Platform uses hotel_platform.
type DB struct {
	App      *pgxpool.Pool
	Platform *pgxpool.Pool
}

// Scope is the tenant context applied to a transaction.
type Scope struct {
	TenantID   uuid.UUID
	IdentityID uuid.UUID
}

// Open connects both pools. platformURL may be empty, in which case platform routes are disabled.
func Open(ctx context.Context, appURL, platformURL string) (*DB, error) {
	app, err := newPool(ctx, appURL)
	if err != nil {
		return nil, fmt.Errorf("app pool: %w", err)
	}
	d := &DB{App: app}
	if platformURL != "" {
		if d.Platform, err = newPool(ctx, platformURL); err != nil {
			app.Close()
			return nil, fmt.Errorf("platform pool: %w", err)
		}
	}
	return d, nil
}

func newPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.ConnConfig.RuntimeParams["application_name"] = "hotel-saas"
	// Statement timeout bounds lock waits and runaway queries.
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "10000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Close closes all pools.
func (d *DB) Close() {
	d.App.Close()
	if d.Platform != nil {
		d.Platform.Close()
	}
}

// TxFunc runs inside a transaction. It may be retried on serialization failures and deadlocks,
// so it must not perform non-transactional side effects.
type TxFunc func(ctx context.Context, tx pgx.Tx) error

// InTenant runs fn in a transaction scoped to a tenant (and optionally an identity).
func (d *DB) InTenant(ctx context.Context, s Scope, fn TxFunc) error {
	if s.TenantID == uuid.Nil {
		return errors.New("db: tenant scope required")
	}
	return d.run(ctx, d.App, s, fn)
}

// InIdentity runs fn with only an identity context: the caller sees its own memberships and their
// tenants, and no other tenant-owned rows.
func (d *DB) InIdentity(ctx context.Context, identityID uuid.UUID, fn TxFunc) error {
	return d.run(ctx, d.App, Scope{IdentityID: identityID}, fn)
}

// Unscoped runs fn with no tenant context. Only global tables (identities, sessions, permissions)
// and SECURITY DEFINER resolver functions are usable; RLS hides every tenant-owned row.
func (d *DB) Unscoped(ctx context.Context, fn TxFunc) error {
	return d.run(ctx, d.App, Scope{}, fn)
}

// InPlatform runs fn on the platform-administration pool.
func (d *DB) InPlatform(ctx context.Context, fn TxFunc) error {
	if d.Platform == nil {
		return errors.New("db: platform pool not configured")
	}
	return d.run(ctx, d.Platform, Scope{}, fn)
}

const maxAttempts = 3

func (d *DB) run(ctx context.Context, pool *pgxpool.Pool, s Scope, fn TxFunc) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = runOnce(ctx, pool, s, fn)
		if err == nil || !retryable(err) || ctx.Err() != nil {
			return err
		}
		time.Sleep(time.Duration(attempt*attempt) * 15 * time.Millisecond)
	}
	return err
}

func runOnce(ctx context.Context, pool *pgxpool.Pool, s Scope, fn TxFunc) (err error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if s.TenantID != uuid.Nil || s.IdentityID != uuid.Nil {
		if _, err = tx.Exec(ctx,
			`SELECT set_config('app.tenant_id', $1, true), set_config('app.identity_id', $2, true)`,
			uuidOrEmpty(s.TenantID), uuidOrEmpty(s.IdentityID)); err != nil {
			return err
		}
	}
	if err = fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func uuidOrEmpty(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

func retryable(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01")
}

// PgCode returns the SQLSTATE and constraint name of a PostgreSQL error, if any.
func PgCode(err error) (code, constraint string) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code, pg.ConstraintName
	}
	return "", ""
}

// IsUniqueViolation reports a unique violation, optionally on a named constraint.
func IsUniqueViolation(err error, constraint string) bool {
	code, c := PgCode(err)
	return code == "23505" && (constraint == "" || c == constraint)
}

// IsExclusionViolation reports an exclusion-constraint violation (overlapping ranges).
func IsExclusionViolation(err error) bool { code, _ := PgCode(err); return code == "23P01" }

// IsCheckViolation reports a CHECK violation, optionally on a named constraint.
func IsCheckViolation(err error, constraint string) bool {
	code, c := PgCode(err)
	return code == "23514" && (constraint == "" || c == constraint)
}

// IsNoRows reports pgx.ErrNoRows.
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
