// Package migrate applies the embedded SQL migrations in version order. Each migration runs in its
// own transaction and is recorded in schema_migrations; an advisory lock serialises concurrent runs.
package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const lockKey = 7_401_998_311

var fileRe = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.(up|down)\.sql$`)

// Migration is one versioned pair of scripts.
type Migration struct {
	Version int
	Name    string
	Up      string
	Down    string
}

// Load reads and validates migrations from fsys.
func Load(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	byVersion := map[int]*Migration{}
	for _, e := range entries {
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		mig := byVersion[v]
		if mig == nil {
			mig = &Migration{Version: v, Name: m[2]}
			byVersion[v] = mig
		} else if mig.Name != m[2] {
			return nil, fmt.Errorf("migration %04d has conflicting names %q and %q", v, mig.Name, m[2])
		}
		if m[3] == "up" {
			mig.Up = string(body)
		} else {
			mig.Down = string(body)
		}
	}
	out := make([]Migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.Up == "" {
			return nil, fmt.Errorf("migration %04d_%s has no up script", m.Version, m.Name)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("migration versions must be contiguous from 0001; found %04d at position %d", m.Version, i+1)
		}
	}
	return out, nil
}

// Runner applies migrations over a single connection owned by the migration role.
type Runner struct {
	Conn       *pgx.Conn
	Migrations []Migration
	Log        func(format string, args ...any)
}

func (r *Runner) logf(format string, args ...any) {
	if r.Log != nil {
		r.Log(format, args...)
	}
}

func (r *Runner) prepare(ctx context.Context) error {
	if _, err := r.Conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	_, err := r.Conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockKey)
	return err
}

func (r *Runner) release(ctx context.Context) {
	_, _ = r.Conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockKey)
}

// Applied returns the applied versions.
func (r *Runner) Applied(ctx context.Context) (map[int]bool, error) {
	rows, err := r.Conn.Query(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	vs, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return nil, err
	}
	out := map[int]bool{}
	for _, v := range vs {
		out[v] = true
	}
	return out, nil
}

// Up applies all pending migrations and returns how many ran.
func (r *Runner) Up(ctx context.Context) (int, error) {
	if err := r.prepare(ctx); err != nil {
		return 0, err
	}
	defer r.release(ctx)
	applied, err := r.Applied(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range r.Migrations {
		if applied[m.Version] {
			continue
		}
		if err := r.exec(ctx, m.Up, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.Version, m.Name); err != nil {
			return n, fmt.Errorf("migration %04d_%s up: %w", m.Version, m.Name, err)
		}
		r.logf("applied %04d_%s", m.Version, m.Name)
		n++
	}
	return n, nil
}

// Down reverts the most recent steps migrations.
func (r *Runner) Down(ctx context.Context, steps int) (int, error) {
	if err := r.prepare(ctx); err != nil {
		return 0, err
	}
	defer r.release(ctx)
	applied, err := r.Applied(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := len(r.Migrations) - 1; i >= 0 && n < steps; i-- {
		m := r.Migrations[i]
		if !applied[m.Version] {
			continue
		}
		if m.Down == "" {
			return n, fmt.Errorf("migration %04d_%s is irreversible", m.Version, m.Name)
		}
		if err := r.exec(ctx, m.Down, `DELETE FROM schema_migrations WHERE version = $1 AND $2::text IS NOT NULL`, m.Version, m.Name); err != nil {
			return n, fmt.Errorf("migration %04d_%s down: %w", m.Version, m.Name, err)
		}
		r.logf("reverted %04d_%s", m.Version, m.Name)
		n++
	}
	return n, nil
}

func (r *Runner) exec(ctx context.Context, script, record string, args ...any) error {
	tx, err := r.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Simple protocol so a script may contain multiple statements.
	if _, err := tx.Exec(ctx, script, pgx.QueryExecModeSimpleProtocol); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, record, args...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
