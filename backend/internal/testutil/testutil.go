// Package testutil provisions an isolated PostgreSQL database per test, migrated with the
// migration role and accessed through the real hotel_app and hotel_platform runtime roles, and
// exposes an HTTP client against the full API.
//
// Environment:
//
//	TEST_DATABASE_ADMIN_URL  superuser (or CREATEDB+CREATEROLE) URL; default postgres:///postgres?host=/tmp
//	TEST_ROLE_PASSWORD       password set on hotel_* roles; default "hotel_test"
//	TEST_REDIS_URL           optional Redis URL; caching and Redis rate limits are disabled when empty
package testutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/cache"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/migrate"
	"github.com/rontech/booking-platform-poc/backend/internal/server"
	"github.com/rontech/booking-platform-poc/backend/migrations"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// AdminURL is the URL used to create and drop test databases.
func AdminURL() string {
	return env("TEST_DATABASE_ADMIN_URL", "postgres:///postgres?host=/tmp&sslmode=disable")
}

// RoleURL returns a URL for dbName connecting as role.
func RoleURL(t testing.TB, role, dbName string) string {
	u, err := url.Parse(AdminURL())
	if err != nil {
		t.Fatalf("parse admin url: %v", err)
	}
	u.User = url.UserPassword(role, env("TEST_ROLE_PASSWORD", "hotel_test"))
	u.Path = "/" + dbName
	return u.String()
}

var seq atomic.Int64

// CreateDatabase creates an empty database owned by hotel_migrator and registers cleanup.
func CreateDatabase(t testing.TB) string {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, AdminURL())
	if err != nil {
		// Acceptance and CI runs set TEST_REQUIRE_DB=1 so a missing database fails instead of
		// silently skipping database verification.
		if os.Getenv("TEST_REQUIRE_DB") == "1" {
			t.Fatalf("PostgreSQL required (TEST_REQUIRE_DB=1) but not available: %v", err)
		}
		t.Skipf("PostgreSQL not available for integration tests (%v); set TEST_DATABASE_ADMIN_URL", err)
	}
	defer admin.Close(ctx)
	pw := env("TEST_ROLE_PASSWORD", "hotel_test")
	for _, role := range []string{"hotel_migrator", "hotel_app", "hotel_platform"} {
		_, err := admin.Exec(ctx, fmt.Sprintf(`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE %s LOGIN; END IF; END $$`, role, role))
		if err != nil {
			t.Fatalf("create role %s: %v", role, err)
		}
		if _, err := admin.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s LOGIN NOBYPASSRLS PASSWORD '%s'`, role, pw)); err != nil {
			t.Fatalf("alter role %s: %v", role, err)
		}
	}
	name := fmt.Sprintf("hotel_test_%d_%d", time.Now().UnixNano()%1e9, seq.Add(1))
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name+` OWNER hotel_migrator`); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), AdminURL())
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
	})
	// btree_gist is trusted, but create it as superuser in case the cluster restricts it.
	dbc, err := pgx.Connect(ctx, strings.Replace(AdminURL(), "/postgres", "/"+name, 1))
	if err == nil {
		_, _ = dbc.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS btree_gist`)
		dbc.Close(ctx)
	}
	return name
}

// Migrator returns a migration runner connected as hotel_migrator.
func Migrator(t testing.TB, dbName string) *migrate.Runner {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), RoleURL(t, "hotel_migrator", dbName))
	if err != nil {
		t.Fatalf("connect migrator: %v", err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	migs, err := migrate.Load(migrations.FS)
	if err != nil {
		t.Fatalf("load migrations: %v", err)
	}
	return &migrate.Runner{Conn: conn, Migrations: migs}
}

// Env is a running API against a fresh database.
type Env struct {
	T        testing.TB
	DBName   string
	DB       *db.DB
	Clock    *clock.Fixed
	Cache    *cache.Cache
	Deps     app.Deps
	Payments *billing.Payments
	Server   *httptest.Server
}

// DefaultNow is the frozen test time: 2026-03-02 15:00 UTC (a Monday).
var DefaultNow = time.Date(2026, 3, 2, 15, 0, 0, 0, time.UTC)

// NewEnv provisions a migrated database and starts the API on an httptest server.
func NewEnv(t testing.TB) *Env { return NewEnvWithRedis(t, os.Getenv("TEST_REDIS_URL"), nil) }

// NewEnvWithRedis is NewEnv with an explicit Redis URL ("" disables Redis) and config overrides.
func NewEnvWithRedis(t testing.TB, redisURL string, tweak func(*config.Config)) *Env {
	t.Helper()
	if os.Getenv("TEST_LOG") == "" {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	}
	name := CreateDatabase(t)
	if _, err := Migrator(t, name).Up(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return Attach(t, name, redisURL, tweak)
}

// Attach starts the API against an existing, already migrated database (used by tests that
// migrate in stages, such as migration verification on a populated database).
func Attach(t testing.TB, name, redisURL string, tweak func(*config.Config)) *Env {
	t.Helper()
	ctx := context.Background()
	database, err := db.Open(ctx, RoleURL(t, "hotel_app", name), RoleURL(t, "hotel_platform", name))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(database.Close)
	c, err := cache.New(redisURL)
	if err != nil {
		t.Fatalf("cache: %v", err)
	}
	t.Cleanup(c.Close)
	clk := clock.NewFixed(DefaultNow)
	cfg := config.Load()
	cfg.SessionTTL = 30 * 24 * time.Hour // tests move the clock across days
	cfg.LookupRateLimit, cfg.LookupRateWindow, cfg.LoginRateLimit, cfg.RegisterRateLimit = 1000, time.Minute, 1000, 100000
	if tweak != nil {
		tweak(&cfg)
	}
	deps := app.Deps{DB: database, Clock: clk, Cache: c, Cfg: cfg, Auth: &auth.Authenticator{DB: database, Clock: clk}}
	payments := &billing.Payments{DB: database, Provider: &billing.Simulator{DB: database}, Clock: clk}
	srv := httptest.NewServer(server.New(deps, payments))
	t.Cleanup(srv.Close)
	return &Env{T: t, DBName: name, DB: database, Clock: clk, Cache: c, Deps: deps, Payments: payments, Server: srv}
}

// Client is an API client holding an optional bearer token.
type Client struct {
	Env   *Env
	Token string
}

// Anon returns an unauthenticated client.
func (e *Env) Anon() *Client { return &Client{Env: e} }

// Resp is a decoded response.
type Resp struct {
	Status int
	Body   map[string]any
	Raw    []byte
	Header http.Header
}

// Do sends a JSON request. headers are alternating key, value pairs.
func (c *Client) Do(method, path string, body any, headers ...string) Resp {
	c.Env.T.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.Env.T.Fatalf("marshal: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Env.Server.URL+"/api/v1"+path, rdr)
	if err != nil {
		c.Env.T.Fatalf("request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.Env.T.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := Resp{Status: res.StatusCode, Raw: raw, Header: res.Header}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

// Must asserts the status code and returns the response.
func (r Resp) Must(t testing.TB, status int) Resp {
	t.Helper()
	if r.Status != status {
		t.Fatalf("expected status %d, got %d: %s", status, r.Status, string(r.Raw))
	}
	return r
}

// Str reads a string at a dotted path ("reservation.id", "items.0.id").
func (r Resp) Str(path string) string {
	v := Get(r.Body, path)
	s, _ := v.(string)
	return s
}

// Num reads a number at a dotted path.
func (r Resp) Num(path string) int64 {
	v := Get(r.Body, path)
	f, _ := v.(float64)
	return int64(f)
}

// Get walks a decoded JSON value by dotted path.
func Get(v any, path string) any {
	for _, part := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[part]
		case []any:
			var i int
			if _, err := fmt.Sscanf(part, "%d", &i); err != nil || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

// Login creates a bearer session.
func (e *Env) Login(email, password string) *Client {
	e.T.Helper()
	r := e.Anon().Do("POST", "/sessions", map[string]any{"email": email, "password": password, "issueBearerToken": true}).Must(e.T, 201)
	return &Client{Env: e, Token: r.Str("token")}
}

// PlatformAdmin creates a platform administrator identity directly (there is no public signup
// for platform administrators) and returns a logged-in client.
func (e *Env) PlatformAdmin(email, password string) *Client {
	e.T.Helper()
	hash, _ := auth.HashPassword(password)
	err := e.DB.Unscoped(context.Background(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name, is_platform_admin)
			VALUES ($1, $2, lower($2), $3, 'Platform Admin', true)`, ids.New(), email, hash)
		return err
	})
	if err != nil {
		e.T.Fatalf("create platform admin: %v", err)
	}
	r := e.Anon().Do("POST", "/platform/sessions", map[string]any{"email": email, "password": password, "issueBearerToken": true}).Must(e.T, 201)
	return &Client{Env: e, Token: r.Str("token")}
}

// Business is a registered tenant with an owner session.
type Business struct {
	TenantID string
	Owner    *Client
	Email    string
}

// Register creates a business and logs its owner in.
func (e *Env) Register(slug string) *Business {
	e.T.Helper()
	email := "owner@" + slug + ".test"
	r := e.Anon().Do("POST", "/businesses", map[string]any{"businessName": strings.ToUpper(slug[:1]) + slug[1:] + " Hotels",
		"businessSlug": slug, "ownerFullName": "Owner " + slug, "ownerEmail": email, "ownerPassword": "correct-horse-battery"}).Must(e.T, 201)
	return &Business{TenantID: r.Str("tenantId"), Owner: e.Login(email, "correct-horse-battery"), Email: email}
}

// Hotel is a published property with room types and rooms.
type Hotel struct {
	ID       string
	Slug     string
	Types    map[string]string   // code -> room type id
	Rooms    map[string]string   // number -> room id
	ByType   map[string][]string // code -> room numbers
	Currency string
}

// HotelSpec describes a property to create: room type code -> (base rate, room numbers).
type HotelSpec struct {
	Slug     string
	Timezone string
	Currency string
	Types    []TypeSpec
	TaxBps   int
}

// TypeSpec describes a room type and its rooms.
type TypeSpec struct {
	Code     string
	Rate     int64
	Adults   int
	Children int
	Rooms    []string
}

// CreateHotel creates and publishes a property through the API.
func (b *Business) CreateHotel(t testing.TB, spec HotelSpec) *Hotel {
	t.Helper()
	if spec.Timezone == "" {
		spec.Timezone = "UTC"
	}
	if spec.Currency == "" {
		spec.Currency = "USD"
	}
	p := b.Owner.Do("POST", "/properties", map[string]any{"name": "Hotel " + spec.Slug, "slug": spec.Slug, "timeZone": spec.Timezone,
		"currency": spec.Currency, "taxRateBps": spec.TaxBps}).Must(t, 201)
	h := &Hotel{ID: p.Str("propertyId"), Slug: spec.Slug, Types: map[string]string{}, Rooms: map[string]string{}, ByType: map[string][]string{}, Currency: spec.Currency}
	base := "/properties/" + h.ID
	for _, ts := range spec.Types {
		adults := ts.Adults
		if adults == 0 {
			adults = 2
		}
		rt := b.Owner.Do("POST", base+"/room-types", map[string]any{"code": ts.Code, "name": ts.Code + " room", "maxAdults": adults,
			"maxChildren": ts.Children, "maxOccupancy": adults + ts.Children, "baseRateMinor": ts.Rate, "currency": spec.Currency}).Must(t, 201)
		h.Types[ts.Code] = rt.Str("roomTypeId")
		for _, n := range ts.Rooms {
			r := b.Owner.Do("POST", base+"/rooms", map[string]any{"roomNumber": n, "roomTypeId": rt.Str("roomTypeId")}).Must(t, 201)
			h.Rooms[n] = r.Str("roomId")
			h.ByType[ts.Code] = append(h.ByType[ts.Code], n)
		}
	}
	b.Owner.Do("PATCH", base, map[string]any{"published": true}).Must(t, 200)
	return h
}

// Base returns the property route prefix.
func (h *Hotel) Base() string { return "/properties/" + h.ID }

// Exec runs SQL as the migration owner (bypasses RLS) for assertions about committed rows.
func (e *Env) Exec(sql string, args ...any) {
	e.T.Helper()
	conn, err := pgx.Connect(context.Background(), RoleURL(e.T, "hotel_migrator", e.DBName))
	if err != nil {
		e.T.Fatalf("connect: %v", err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		e.T.Fatalf("exec: %v", err)
	}
}

// QueryInt runs a scalar query as the migration owner.
func (e *Env) QueryInt(sql string, args ...any) int64 {
	e.T.Helper()
	conn, err := pgx.Connect(context.Background(), RoleURL(e.T, "hotel_migrator", e.DBName))
	if err != nil {
		e.T.Fatalf("connect: %v", err)
	}
	defer conn.Close(context.Background())
	var n int64
	if err := conn.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.T.Fatalf("query %q: %v", sql, err)
	}
	return n
}
