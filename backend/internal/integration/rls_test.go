package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// These tests talk to PostgreSQL directly as the runtime roles to prove isolation does not depend
// on application WHERE clauses.
func TestRowLevelSecurityWithRuntimeRole(t *testing.T) {
	e := testutil.NewEnv(t)
	a, ha := standardHotel(t, e, "rls-a")
	b, hb := standardHotel(t, e, "rls-b")
	staffBooking(t, a.Owner, ha, "2026-03-10", "2026-03-11", []map[string]any{line(ha.Types["STD"], "")}, nil).Must(t, 201)
	staffBooking(t, b.Owner, hb, "2026-03-10", "2026-03-11", []map[string]any{line(hb.Types["STD"], "")}, nil).Must(t, 201)
	ctx := context.Background()
	tenantA, tenantB := uuid.MustParse(a.TenantID), uuid.MustParse(b.TenantID)

	count := func(scope db.Scope, table string) int {
		var n int
		run := e.DB.InTenant
		if scope.TenantID == uuid.Nil {
			run = func(ctx context.Context, _ db.Scope, fn db.TxFunc) error { return e.DB.Unscoped(ctx, fn) }
		}
		if err := run(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n)
		}); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	for _, table := range []string{"properties", "rooms", "reservations", "guests", "folio_entries", "room_allocations", "audit_events", "roles"} {
		if n := count(db.Scope{}, table); n != 0 {
			t.Errorf("%s: no tenant context must see nothing, saw %d", table, n)
		}
		na, nb := count(db.Scope{TenantID: tenantA}, table), count(db.Scope{TenantID: tenantB}, table)
		total := int(e.QueryInt(`SELECT count(*) FROM ` + table + ` WHERE tenant_id IS NOT NULL`))
		if na == 0 || nb == 0 || na+nb != total {
			t.Errorf("%s: tenant A sees %d, B sees %d, total %d", table, na, nb, total)
		}
	}

	// Writes are checked too: tenant A cannot insert or move rows into tenant B.
	err := e.DB.InTenant(ctx, db.Scope{TenantID: tenantA}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO buildings (tenant_id, property_id, id, code, name) VALUES ($1, $2, $3, 'X', 'X')`, tenantB, uuid.MustParse(hb.ID), uuid.New())
		return err
	})
	if code, _ := db.PgCode(err); code != "42501" {
		t.Fatalf("cross-tenant insert must violate RLS, got %v", err)
	}
	err = e.DB.InTenant(ctx, db.Scope{TenantID: tenantA}, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE rooms SET notes = 'hijack' WHERE property_id = $1`, uuid.MustParse(hb.ID))
		if err == nil && tag.RowsAffected() != 0 {
			t.Error("tenant A updated tenant B rows")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// Append-only financial history: the runtime role cannot update or delete posted entries.
	err = e.DB.InTenant(ctx, db.Scope{TenantID: tenantA}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE folio_entries SET amount_minor = 1`)
		return err
	})
	if code, _ := db.PgCode(err); code != "42501" {
		t.Fatalf("folio entries must be immutable for the runtime role, got %v", err)
	}
}

func TestTenantContextDoesNotLeakAcrossPooledConnections(t *testing.T) {
	e := testutil.NewEnv(t)
	a, ha := standardHotel(t, e, "pool")
	staffBooking(t, a.Owner, ha, "2026-03-10", "2026-03-11", []map[string]any{line(ha.Types["STD"], "")}, nil).Must(t, 201)
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(testutil.RoleURL(t, "hotel_app", e.DBName))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1 // every transaction reuses the same physical connection
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	d := &db.DB{App: pool}
	tenant := uuid.MustParse(a.TenantID)
	for i := 0; i < 20; i++ {
		var scoped, unscoped int
		if err := d.InTenant(ctx, db.Scope{TenantID: tenant}, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM reservations`).Scan(&scoped)
		}); err != nil {
			t.Fatal(err)
		}
		if err := d.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM reservations`).Scan(&unscoped)
		}); err != nil {
			t.Fatal(err)
		}
		// A failed transaction must not leave context behind either.
		_ = d.InTenant(ctx, db.Scope{TenantID: tenant}, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT 1/0`)
			return err
		})
		if scoped != 1 || unscoped != 0 {
			t.Fatalf("iteration %d: scoped=%d unscoped=%d", i, scoped, unscoped)
		}
	}
	var setting string
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if err := conn.QueryRow(ctx, `SELECT coalesce(current_setting('app.tenant_id', true), '')`).Scan(&setting); err != nil {
		t.Fatal(err)
	}
	if setting != "" {
		t.Fatalf("session-level tenant context leaked: %q", setting)
	}
}

func TestTenantAwareForeignKeysRejectCrossTenantReferences(t *testing.T) {
	e := testutil.NewEnv(t)
	a, ha := standardHotel(t, e, "fk-a")
	_, hb := standardHotel(t, e, "fk-b")
	conn, err := pgx.Connect(context.Background(), testutil.RoleURL(t, "hotel_migrator", e.DBName)) // owner: RLS not applied
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	// Tenant A row pointing at tenant B's room type: the composite key (tenant, property, id) fails.
	_, err = conn.Exec(context.Background(), `INSERT INTO rooms (tenant_id, property_id, id, room_type_id, number) VALUES ($1, $2, $3, $4, 'X1')`,
		a.TenantID, ha.ID, uuid.New(), hb.Types["STD"])
	if code, _ := db.PgCode(err); code != "23503" {
		t.Fatalf("expected FK violation, got %v", err)
	}
	// Same tenant but another property is also rejected (property-aware keys).
	h2 := a.CreateHotel(t, testutil.HotelSpec{Slug: "fk-a-two", Types: []testutil.TypeSpec{{Code: "STD", Rate: 1, Rooms: []string{"9"}}}})
	_, err = conn.Exec(context.Background(), `INSERT INTO rooms (tenant_id, property_id, id, room_type_id, number) VALUES ($1, $2, $3, $4, 'X2')`,
		a.TenantID, h2.ID, uuid.New(), ha.Types["STD"])
	if code, _ := db.PgCode(err); code != "23503" {
		t.Fatalf("expected property-aware FK violation, got %v", err)
	}
}

func TestRuntimeRolesAreNotPrivileged(t *testing.T) {
	e := testutil.NewEnv(t)
	for _, role := range []string{"hotel_app", "hotel_platform"} {
		if n := e.QueryInt(`SELECT count(*) FROM pg_roles WHERE rolname = $1 AND (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb)`, role); n != 0 {
			t.Errorf("%s must not be privileged", role)
		}
		if n := e.QueryInt(`SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner = $1`, role); n != 0 {
			t.Errorf("%s must not own tables", role)
		}
	}
	// Every table with a tenant_id column has RLS enabled. sessions is the one deliberate exception:
	// it is a global authentication table looked up by token hash before any tenant is known, and
	// its tenant_id only records the session's active tenant.
	conn, err := pgx.Connect(context.Background(), testutil.RoleURL(t, "hotel_migrator", e.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(context.Background(), `
		SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r' AND NOT c.relrowsecurity AND c.relname <> 'sessions'
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'tenant_id')`)
	if err != nil {
		t.Fatal(err)
	}
	missing, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	if len(missing) > 0 {
		t.Fatalf("tenant tables without RLS: %s", strings.Join(missing, ", "))
	}
}

func TestMigrationsUpDownUp(t *testing.T) {
	name := testutil.CreateDatabase(t)
	r := testutil.Migrator(t, name)
	ctx := context.Background()
	n, err := r.Up(ctx)
	if err != nil || n != len(r.Migrations) {
		t.Fatalf("up from empty: %d %v", n, err)
	}
	if n, err := r.Up(ctx); err != nil || n != 0 {
		t.Fatalf("second up must be a no-op: %d %v", n, err)
	}
	if n, err := r.Down(ctx, len(r.Migrations)); err != nil || n != len(r.Migrations) {
		t.Fatalf("down all: %d %v", n, err)
	}
	var tables int
	if err := r.Conn.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'schema_migrations'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("down must remove every table, %d left (%v)", tables, err)
	}
	if n, err := r.Up(ctx); err != nil || n != len(r.Migrations) {
		t.Fatalf("re-up after down: %d %v", n, err)
	}
	// Previously migrated database: roll back the last two and re-apply.
	if _, err := r.Down(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Up(ctx); err != nil || n != 2 {
		t.Fatalf("partial re-up: %d %v", n, err)
	}
}
