// Command seed loads repeatable demo data: a platform administrator and three tenants with
// different property layouts, room types, staff assignments, and sample operational records.
// It drives the real API in-process so seeded data passes the same validation and invariants as
// user input. Seeds are separate from migrations and skip work that already exists.
//
// Environment: DATABASE_URL, PLATFORM_DATABASE_URL (as for the API), SEED_PASSWORD (default
// "Password123!"), SEED_PLATFORM_EMAIL (default admin@platform.local).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/cache"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/logging"
	"github.com/rontech/booking-platform-poc/backend/internal/server"
)

type client struct {
	h     http.Handler
	token string
}

func (c *client) do(method, path string, body any, headers ...string) (int, map[string]any) {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (c *client) must(want int, method, path string, body any, headers ...string) map[string]any {
	code, out := c.do(method, path, body, headers...)
	if code != want {
		panic(fmt.Sprintf("%s %s: expected %d, got %d: %v", method, path, want, code, out))
	}
	return out
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

type roomTypeSpec struct {
	code, name       string
	rate             int64
	adults, children int
	rooms            []string
	floor            int // index into floors (-1 for none)
}

type propertySpec struct {
	name, slug, tz, currency string
	taxBps                   int
	buildings                []string // building codes; each gets two floors
	types                    []roomTypeSpec
}

type tenantSpec struct {
	business, legal, slug, ownerEmail string
	properties                        []propertySpec
	staff                             []staffSpec
}

type staffSpec struct {
	email, name, role string
	props             []int // property indexes; empty = none (tenant-wide roles rely on properties.all)
}

var tenants = []tenantSpec{
	{business: "Harbor Hotels", legal: "Harbor Hotels LLC", slug: "harbor", ownerEmail: "owner@harbor.test",
		properties: []propertySpec{
			{name: "Harbor Grand", slug: "harbor-grand", tz: "America/New_York", currency: "USD", taxBps: 875, buildings: []string{"MAIN", "ANNEX"},
				types: []roomTypeSpec{
					{"STD", "Standard Queen", 14900, 2, 1, []string{"101", "102", "103", "104"}, 0},
					{"DLX", "Deluxe King", 21900, 2, 2, []string{"201", "202", "203"}, 1},
					{"STE", "Harbor Suite", 39900, 4, 2, []string{"A301"}, 3},
				}},
			{name: "Harbor Inn Airport", slug: "harbor-airport", tz: "America/Chicago", currency: "USD", buildings: []string{"INN"},
				types: []roomTypeSpec{{"STD", "Standard Double", 11900, 2, 0, []string{"11", "12", "13", "14", "15"}, 0}}},
		},
		staff: []staffSpec{
			{"manager@harbor.test", "Maya Manager", "Manager", []int{0}},
			{"frontdesk@harbor.test", "Felix Frontdesk", "Receptionist", []int{0}},
			{"housekeeping@harbor.test", "Hana Housekeeping", "Housekeeping", []int{0}},
			{"accounts@harbor.test", "Arjun Accounts", "Accountant", []int{0, 1}},
			{"airport@harbor.test", "Ari Airport", "Receptionist", []int{1}},
		}},
	{business: "Alpine Lodges", legal: "Alpine Lodges AG", slug: "alpine", ownerEmail: "owner@alpine.test",
		properties: []propertySpec{
			{name: "Alpine Chalet", slug: "alpine-chalet", tz: "Europe/Zurich", currency: "CHF", taxBps: 380,
				types: []roomTypeSpec{
					{"TWIN", "Twin Room", 18000, 2, 0, []string{"T1", "T2", "T3"}, -1},
					{"FAM", "Family Room", 26000, 2, 2, []string{"F1", "F2"}, -1},
				}},
		},
		staff: []staffSpec{{"reception@alpine.test", "Reto Reception", "Receptionist", []int{0}}}},
	{business: "Sakura Stays", legal: "Sakura Stays K.K.", slug: "sakura", ownerEmail: "owner@sakura.test",
		properties: []propertySpec{
			{name: "Sakura Kyoto", slug: "sakura-kyoto", tz: "Asia/Tokyo", currency: "JPY", taxBps: 1000, buildings: []string{"HONKAN"},
				types: []roomTypeSpec{
					{"JPN", "Japanese Tatami Room", 18000, 3, 1, []string{"301", "302", "303", "304"}, 1},
					{"WST", "Western Twin", 15000, 2, 0, []string{"201", "202"}, 0},
				}},
		},
		staff: []staffSpec{
			{"manager@sakura.test", "Sora Manager", "Manager", []int{0}},
			{"cleaning@sakura.test", "Kei Cleaning", "Housekeeping", []int{0}},
		}},
}

func main() {
	cfg := config.Load()
	logging.Setup(cfg.LogLevel, "seed")
	ctx := context.Background()
	database, err := db.Open(ctx, cfg.DatabaseURL, cfg.PlatformDatabaseURL)
	if err != nil {
		slog.Error("database unavailable", "err", err)
		os.Exit(1)
	}
	defer database.Close()
	c, _ := cache.New("")
	clk := clock.Real{}
	cfg.RegisterRateLimit, cfg.LoginRateLimit = 1000, 1000
	deps := app.Deps{DB: database, Clock: clk, Cache: c, Cfg: cfg, Auth: &auth.Authenticator{DB: database, Clock: clk}}
	handler := server.New(deps, &billing.Payments{DB: database, Provider: &billing.Simulator{DB: database}, Clock: clk})
	password := envOr("SEED_PASSWORD", "Password123!")

	defer func() {
		if r := recover(); r != nil {
			slog.Error("seed failed", "err", r)
			os.Exit(1)
		}
	}()
	seedPlatformAdmin(ctx, database, envOr("SEED_PLATFORM_EMAIL", "admin@platform.local"), password)
	for _, t := range tenants {
		seedTenant(handler, t, password)
	}
	printCounts(ctx, database)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func seedPlatformAdmin(ctx context.Context, d *db.DB, email, password string) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		panic(err)
	}
	err = d.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name, is_platform_admin)
			VALUES ($1, $2, lower($2), $3, 'Platform Administrator', true) ON CONFLICT (email_normalized) DO NOTHING`, ids.New(), email, hash)
		return err
	})
	if err != nil {
		panic(err)
	}
	slog.Info("platform administrator ready", "email", email)
}

func seedTenant(h http.Handler, t tenantSpec, password string) {
	anon := &client{h: h}
	if code, _ := anon.do("POST", "/sessions", map[string]any{"email": t.ownerEmail, "password": password}); code == 201 {
		slog.Info("tenant already seeded; skipping", "tenant", t.business)
		return
	}
	anon.must(201, "POST", "/businesses", map[string]any{"businessName": t.business, "legalName": t.legal, "businessSlug": t.slug,
		"ownerFullName": "Owner of " + t.business, "ownerEmail": t.ownerEmail, "ownerPassword": password})
	login := anon.must(201, "POST", "/sessions", map[string]any{"email": t.ownerEmail, "password": password, "issueBearerToken": true})
	owner := &client{h: h, token: str(login, "token")}
	owner.must(200, "PATCH", "/tenant/settings", map[string]any{"supportEmail": "help@" + t.slug + ".test", "brandPrimaryColor": "#1f4b99",
		"invoiceFooterText": t.legal + " · Thank you for staying with us."})

	var propertyIDs []string
	for _, ps := range t.properties {
		propertyIDs = append(propertyIDs, seedProperty(owner, ps))
	}
	for _, s := range t.staff {
		var assigned []string
		for _, i := range s.props {
			assigned = append(assigned, propertyIDs[i])
		}
		owner.must(201, "POST", "/tenant/staff", map[string]any{"fullName": s.name, "email": s.email, "password": password,
			"roleIds": []string{roleID(owner, s.role)}, "assignedPropertyIds": assigned})
	}
	seedOperations(owner, propertyIDs[0], t.properties[0])
	slog.Info("tenant seeded", "tenant", t.business, "properties", len(propertyIDs), "staff", len(t.staff))
}

func roleID(c *client, name string) string {
	roles := c.must(200, "GET", "/tenant/roles", nil)
	for _, r := range roles["items"].([]any) {
		if m := r.(map[string]any); m["name"] == name {
			return m["roleId"].(string)
		}
	}
	panic("role not found: " + name)
}

func seedProperty(owner *client, ps propertySpec) string {
	p := owner.must(201, "POST", "/properties", map[string]any{"name": ps.name, "slug": ps.slug, "timeZone": ps.tz, "currency": ps.currency,
		"taxRateBps": ps.taxBps, "description": ps.name + " — demo property.", "address": "1 Demo Street",
		"checkInTime": "15:00", "checkOutTime": "11:00", "contactEmail": "frontdesk@" + ps.slug + ".test"})
	id := str(p, "propertyId")
	base := "/properties/" + id
	var floors []string
	for _, code := range ps.buildings {
		b := owner.must(201, "POST", base+"/buildings", map[string]any{"name": code + " building", "code": code})
		for level := 1; level <= 2; level++ {
			f := owner.must(201, "POST", base+"/floors", map[string]any{"buildingId": str(b, "buildingId"), "name": fmt.Sprintf("%s floor %d", code, level), "levelNumber": level})
			floors = append(floors, str(f, "floorId"))
		}
	}
	for _, rt := range ps.types {
		t := owner.must(201, "POST", base+"/room-types", map[string]any{"code": rt.code, "name": rt.name, "maxOccupancy": rt.adults + rt.children,
			"maxAdults": rt.adults, "maxChildren": rt.children, "baseRateMinor": rt.rate, "currency": ps.currency,
			"description": rt.name + " with city views.", "amenities": []string{"wifi", "air_conditioning"}})
		typeID := str(t, "roomTypeId")
		owner.must(201, "POST", base+"/rate-plans", map[string]any{"roomTypeId": typeID, "code": rt.code + "-FLEX", "name": "Flexible",
			"nightlyRateMinor": rt.rate, "currency": ps.currency, "refundable": true})
		owner.must(201, "POST", base+"/rate-plans", map[string]any{"roomTypeId": typeID, "code": rt.code + "-CORP", "name": "Corporate (staff only)",
			"nightlyRateMinor": rt.rate * 85 / 100, "currency": ps.currency, "refundable": true, "isPublic": false})
		for _, n := range rt.rooms {
			body := map[string]any{"roomTypeId": typeID, "roomNumber": n}
			if rt.floor >= 0 && rt.floor < len(floors) {
				body["floorId"] = floors[rt.floor]
			}
			owner.must(201, "POST", base+"/rooms", body)
		}
	}
	year := time.Now().Year()
	owner.must(201, "POST", base+"/seasonal-rules", map[string]any{"name": "Summer peak", "startDate": fmt.Sprintf("%d-07-01", year),
		"endDate": fmt.Sprintf("%d-09-01", year), "adjustmentType": "percentage", "adjustmentValue": 20})
	owner.must(200, "PATCH", base, map[string]any{"published": true})
	return id
}

// seedOperations creates sample reservations, stays, payments, a room block, and stock records.
func seedOperations(owner *client, propertyID string, ps propertySpec) {
	base := "/properties/" + propertyID
	types := owner.must(200, "GET", base+"/room-types", nil)["items"].([]any)
	typeID := func(i int) string { return types[i].(map[string]any)["roomTypeId"].(string) }
	prop := owner.must(200, "GET", base, nil)
	loc, _ := time.LoadLocation(str(prop, "timeZone"))
	today := dates.BusinessDate(time.Now(), loc)
	day := func(n int) string { return dates.Format(today.AddDate(0, 0, n)) }
	guest := func(first, last string) map[string]any {
		return map[string]any{"firstName": first, "lastName": last, "email": first + "." + last + "@example.com"}
	}
	book := func(arr, dep int, g map[string]any, typ int, source string) string {
		r := owner.must(201, "POST", base+"/reservations", map[string]any{"source": source, "arrival": day(arr), "departure": day(dep), "adults": 2,
			"primaryGuest": g, "roomLines": []any{map[string]any{"roomTypeId": typeID(typ), "quantity": 1}}})
		return str(r, "reservationId")
	}
	// In-house guest with a deposit.
	inHouse := book(0, 3, guest("Ada", "Lovelace"), 0, "walk_in")
	owner.must(200, "POST", base+"/reservations/"+inHouse+"/check-in", map[string]any{})
	detail := owner.must(200, "GET", base+"/reservations/"+inHouse, nil)
	folio := str(detail, "folioId")
	owner.must(201, "POST", base+"/folios/"+folio+"/payments", map[string]any{"amountMinor": 10000, "currency": ps.currency, "method": "cash", "note": "deposit"},
		"Idempotency-Key", "seed-deposit-"+inHouse)
	// Upcoming bookings across room types and sources.
	book(2, 5, guest("Grace", "Hopper"), 1%len(types), "phone")
	book(7, 9, guest("Alan", "Turing"), 0, "corporate")
	cancelled := book(10, 12, guest("Edsger", "Dijkstra"), 0, "other")
	owner.must(200, "POST", base+"/reservations/"+cancelled+"/cancel", map[string]any{"reason": "guest changed plans"})
	// Maintenance block on the last room of the first type next week.
	rooms := owner.must(200, "GET", base+"/rooms", nil)["items"].([]any)
	last := rooms[len(rooms)-1].(map[string]any)["roomId"].(string)
	owner.must(200, "POST", base+"/rooms/"+last+"/status", map[string]any{"status": "maintenance", "startDate": day(14), "endDate": day(16), "reason": "carpet replacement"})
	// Materials: catalogue, locations, departments, stock receipts, and attributed consumption.
	sup := owner.must(201, "POST", base+"/suppliers", map[string]any{"name": "CleanCo Supplies", "contactEmail": "orders@cleanco.test", "leadTimeDays": 3})
	store := owner.must(201, "POST", base+"/storage-locations", map[string]any{"name": "Main store", "code": "MAIN"})
	floor := owner.must(201, "POST", base+"/storage-locations", map[string]any{"name": "Floor 1 closet", "code": "F1"})
	hk := owner.must(201, "POST", base+"/departments", map[string]any{"name": "Housekeeping", "code": "HK"})
	for _, m := range []struct {
		sku, name, cat, unit string
		threshold, qty       int
	}{{"TOWEL-BATH", "Bath towel", "Linen", "piece", 40, 120}, {"SOAP-50", "Soap bar 50g", "Amenities", "piece", 100, 150}, {"DET-5L", "Detergent 5L", "Cleaning", "bottle", 5, 8}} {
		mat := owner.must(201, "POST", base+"/materials", map[string]any{"sku": m.sku, "name": m.name, "categoryName": m.cat, "baseUnit": m.unit,
			"reorderThreshold": m.threshold, "supplierId": str(sup, "supplierId")})
		owner.must(201, "POST", base+"/stock-movements", map[string]any{"movementType": "receipt", "materialId": str(mat, "materialId"),
			"quantity": m.qty, "toLocationId": str(store, "locationId"), "reason": "opening stock"})
		owner.must(201, "POST", base+"/stock-movements", map[string]any{"movementType": "transfer", "materialId": str(mat, "materialId"),
			"quantity": max(m.qty/4, 1), "fromLocationId": str(store, "locationId"), "toLocationId": str(floor, "locationId"), "reason": "floor restock"})
		owner.must(201, "POST", base+"/stock-movements", map[string]any{"movementType": "consumption", "materialId": str(mat, "materialId"),
			"quantity": max(m.qty/10, 1), "fromLocationId": str(floor, "locationId"), "departmentId": str(hk, "departmentId"), "roomId": last, "reason": "room turnover"})
	}
}

func printCounts(ctx context.Context, d *db.DB) {
	var tenantsN, props, rooms, reservations, staff, movements int
	_ = d.InPlatform(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM tenants), (SELECT count(*) FROM properties), (SELECT count(*) FROM rooms),
			(SELECT count(*) FROM memberships)`).Scan(&tenantsN, &props, &rooms, &staff)
	})
	ids := []string{}
	_ = d.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT app_active_tenant_ids()::text`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	for _, id := range ids {
		var r, m int
		_ = d.InTenant(ctx, db.Scope{TenantID: mustUUID(id)}, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM reservations), (SELECT count(*) FROM stock_movements)`).Scan(&r, &m)
		})
		reservations += r
		movements += m
	}
	slog.Info("seed complete", "tenants", tenantsN, "properties", props, "rooms", rooms, "memberships", staff,
		"reservations", reservations, "stockMovements", movements)
}

func mustUUID(s string) uuid.UUID { return uuid.MustParse(s) }
