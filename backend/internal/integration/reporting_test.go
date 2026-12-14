package integration_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// reportFixture builds a tenant, a property, and committed operational and financial rows directly
// in SQL (as the schema owner), so the report can be reconciled against known source rows.
type reportFixture struct {
	tenant, property, other string
	ownerEmail              string
	opsEmail, noRepEmail    string
}

func execScript(t *testing.T, e *testutil.Env, sql string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), testutil.RoleURL(t, "hotel_migrator", e.DBName))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), sql, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("fixture: %v", err)
	}
}

func newReportFixture(t *testing.T, e *testutil.Env) reportFixture {
	t.Helper()
	f := reportFixture{tenant: ids.New().String(), property: ids.New().String(), other: ids.New().String(),
		ownerEmail: "owner@report.test", opsEmail: "ops@report.test", noRepEmail: "desk@report.test"}
	hash, err := auth.HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	id := func() string { return ids.New().String() }
	var sb strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&sb, format+";\n", a...) }
	T, P := f.tenant, f.property

	w(`INSERT INTO tenants (id, name, slug) VALUES ('%s', 'Report Hotels', 'report-hotels')`, T)
	// Identities, roles, memberships.
	type member struct{ email, perms string }
	members := []member{
		{f.ownerEmail, "'" + strings.Join(auth.AllPermissions, "','") + "'"},
		{f.opsEmail, "'reports.read'"},
		{f.noRepEmail, "'reservations.read'"},
	}
	membership := map[string]string{}
	for _, mb := range members {
		ident, role, ms := id(), id(), id()
		membership[mb.email] = ms
		w(`INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ('%s', '%s', '%s', '%s', 'Staff')`,
			ident, mb.email, mb.email, hash)
		w(`INSERT INTO roles (tenant_id, id, name) VALUES ('%s', '%s', 'Role %s')`, T, role, mb.email)
		w(`INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT '%s', '%s', unnest(ARRAY[%s])`, T, role, mb.perms)
		w(`INSERT INTO memberships (tenant_id, id, identity_id) VALUES ('%s', '%s', '%s')`, T, ms, ident)
		w(`INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ('%s', '%s', '%s')`, T, ms, role)
	}
	// Property (assigned to the two restricted staff) and an unassigned second property.
	w(`INSERT INTO properties (tenant_id, id, name, slug, status, timezone, currency) VALUES ('%s', '%s', 'Report Main', 'report-main', 'published', 'UTC', 'USD')`, T, P)
	w(`INSERT INTO properties (tenant_id, id, name, slug, status, timezone, currency) VALUES ('%s', '%s', 'Report Other', 'report-other', 'published', 'UTC', 'USD')`, T, f.other)
	for _, email := range []string{f.opsEmail, f.noRepEmail} {
		w(`INSERT INTO property_assignments (tenant_id, membership_id, property_id) VALUES ('%s', '%s', '%s')`, T, membership[email], P)
	}
	rt := id()
	w(`INSERT INTO room_types (tenant_id, property_id, id, code, name, max_adults, max_occupancy, base_rate_minor) VALUES ('%s', '%s', '%s', 'STD', 'Standard', 2, 2, 10000)`, T, P, rt)
	rooms := map[string]string{}
	for _, n := range []string{"101", "102", "103", "104"} {
		rooms[n] = id()
		active := n != "104" // 104 is inactive and never sellable
		w(`INSERT INTO rooms (tenant_id, property_id, id, room_type_id, number, is_active) VALUES ('%s', '%s', '%s', '%s', '%s', %t)`, T, P, rooms[n], rt, n, active)
	}
	// Out-of-service block on 103 for the nights of 03-10 and 03-11.
	w(`INSERT INTO room_blocks (tenant_id, property_id, id, room_id, kind, during, reason) VALUES ('%s', '%s', '%s', '%s', 'out_of_service', '[2026-03-10,2026-03-12)', 'leak')`, T, P, id(), rooms["103"])

	guest := id()
	w(`INSERT INTO guests (tenant_id, id, first_name, last_name) VALUES ('%s', '%s', 'Grace', 'Hopper')`, T, guest)
	res := func(status, arrival, departure string) (string, string) {
		r, folio := id(), id()
		w(`INSERT INTO reservations (tenant_id, property_id, id, booking_reference, source, status, arrival, departure, adults, primary_guest_id, currency,
			policy_version_id, agreed_terms)
			VALUES ('%s', '%s', '%s', '%s', 'walk_in', '%s', '%s', '%s', 1, '%s', 'USD', (SELECT id FROM policy_versions WHERE property_id = '%s' AND is_legacy), '{}')`,
			T, P, r, ids.BookingReference(), status, arrival, departure, guest, P)
		w(`INSERT INTO folios (tenant_id, property_id, id, reservation_id, currency) VALUES ('%s', '%s', '%s', '%s', 'USD')`, T, P, folio, r)
		return r, folio
	}
	alloc := func(r, room, stay, status string) {
		w(`INSERT INTO room_allocations (tenant_id, property_id, id, room_id, reservation_id, line_no, stay, status) VALUES ('%s', '%s', '%s', '%s', '%s', 1, '%s', '%s')`,
			T, P, id(), rooms[room], r, stay, status)
	}
	// cols/vals are appended verbatim (each starting with ", ") to the insert.
	entryX := func(folio, typ, category, date string, amount int64, cols, vals string) string {
		e := id()
		w(`INSERT INTO folio_entries (tenant_id, property_id, id, folio_id, entry_type, category, amount_minor, currency, business_date, description%s)
			VALUES ('%s', '%s', '%s', '%s', '%s', '%s', %d, 'USD', '%s', 'fixture'%s)`, cols, T, P, e, folio, typ, category, amount, date, vals)
		return e
	}
	entry := func(folio, typ, category, date string, amount int64, _ string) string {
		return entryX(folio, typ, category, date, amount, "", "")
	}
	credit := func(folio, applies, kind, category, date string, amount int64) {
		entryX(folio, "credit", category, date, amount, ", credit_kind, applies_to_entry_id", fmt.Sprintf(", '%s', '%s'", kind, applies))
	}

	// R1: completed stay in 101 for 03-09..03-11 with a discount on the first night.
	r1, f1 := res("checked_out", "2026-03-09", "2026-03-12")
	alloc(r1, "101", "[2026-03-09,2026-03-12)", "completed")
	c1 := entry(f1, "charge", "room", "2026-03-09", 10000, "")
	entry(f1, "charge", "room", "2026-03-10", 10000, "")
	entry(f1, "charge", "room", "2026-03-11", 10000, "")
	credit(f1, c1, "discount", "room", "2026-03-09", 1000)
	entry(f1, "charge", "tax", "2026-03-10", 500, "")
	entry(f1, "charge", "fee", "2026-03-11", 2000, "")
	// R2: confirmed stay in 102 for the night of 03-10.
	r2, f2 := res("confirmed", "2026-03-10", "2026-03-11")
	alloc(r2, "102", "[2026-03-10,2026-03-11)", "confirmed")
	entry(f2, "charge", "room", "2026-03-10", 12000, "")
	// R3: cancelled; released allocation and a fully credited room charge.
	r3, f3 := res("cancelled", "2026-03-11", "2026-03-13")
	alloc(r3, "102", "[2026-03-11,2026-03-13)", "released")
	c3 := entry(f3, "charge", "room", "2026-03-11", 8000, "")
	credit(f3, c3, "cancellation", "room", "2026-03-11", 8000)
	// Payment of 20000 on 03-10 and a refund of 5000 on 03-12 against R1's folio.
	pay, ref := id(), id()
	w(`INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider, provider_operation_id, business_date)
		VALUES ('%s', '%s', '%s', '%s', 'capture', 'cash', 'succeeded', 20000, 'USD', 'manual', 'op_%s', '2026-03-10')`, T, P, pay, f1, pay)
	w(`INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider, provider_operation_id, original_payment_id, purpose, business_date)
		VALUES ('%s', '%s', '%s', '%s', 'refund', 'cash', 'succeeded', 5000, 'USD', 'manual', 'op_%s', '%s', 'refund', '2026-03-12')`, T, P, ref, f1, ref, pay)
	entryX(f1, "payment", "payment", "2026-03-10", 20000, ", payment_operation_id", fmt.Sprintf(", '%s'", pay))
	entryX(f1, "refund", "payment", "2026-03-12", 5000, ", payment_operation_id", fmt.Sprintf(", '%s'", ref))
	// Entries outside the range must not count.
	entry(f2, "charge", "room", "2026-03-20", 99999, "")

	execScript(t, e, sb.String())
	return f
}

func money(r testutil.Resp, path string) int64 { return r.Num(path + ".amountMinor") }

func TestReportDashboardReconcilesWithSourceRows(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newReportFixture(t, e)
	owner := e.Login(f.ownerEmail, "correct-horse-battery")
	base := "/properties/" + f.property + "/reports/dashboard"

	r := owner.Do("GET", base+"?from=2026-03-08&to=2026-03-12&granularity=daily", nil).Must(t, 200)
	// Occupied counts stay activity only: R1's completed stay on 03-09, 03-10, 03-11 = 3. R2 is confirmed but
	// never checked in, so it is not occupied. Sellable: 3 active rooms x 5 nights minus 2 blocked = 13.
	if r.Num("totals.occupiedRoomNights") != 3 || r.Num("totals.sellableRoomNights") != 13 || r.Num("totals.outOfServiceRoomNights") != 2 {
		t.Fatalf("unexpected room nights: %s", r.Raw)
	}
	// Lodging: 30000 + 12000 + 8000 - 1000 discount - 8000 cancellation = 41000.
	if money(r, "totals.lodgingRevenue") != 41000 || money(r, "totals.taxTotal") != 500 || money(r, "totals.feesTotal") != 2000 ||
		money(r, "totals.paymentsCollected") != 20000 || money(r, "totals.cashRefunds") != 5000 {
		t.Fatalf("unexpected financial totals: %s", r.Raw)
	}
	if money(r, "totals.adr") != 13667 || money(r, "totals.revpar") != 3154 { // 41000/3 = 13666.7, 41000/13 = 3153.8
		t.Fatalf("unexpected ADR/RevPAR: %s", r.Raw)
	}
	if occ, _ := testutil.Get(r.Body, "totals.occupancyRate").(float64); occ != 0.2308 {
		t.Fatalf("occupancy = %v", occ)
	}
	if n := len(testutil.Get(r.Body, "periods").([]any)); n != 5 {
		t.Fatalf("expected 5 daily periods, got %d", n)
	}
	// 03-08 has nothing occupied: ADR undefined (null), RevPAR zero.
	if testutil.Get(r.Body, "periods.0.adr") != nil || money(r, "periods.0.revpar") != 0 {
		t.Fatalf("unexpected empty-day metrics: %v", testutil.Get(r.Body, "periods.0"))
	}
	// 03-10: lodging 10000 + 12000, sellable 2, occupied 1 (R1 only; R2 has not checked in).
	if r.Str("periods.2.periodStart") != "2026-03-10" || money(r, "periods.2.lodgingRevenue") != 22000 ||
		r.Num("periods.2.sellableRoomNights") != 2 || r.Num("periods.2.occupiedRoomNights") != 1 || money(r, "periods.2.revpar") != 11000 {
		t.Fatalf("unexpected 03-10 row: %v", testutil.Get(r.Body, "periods.2"))
	}

	// Weekly: 2026-03-08 is a Sunday, so the first ISO-week bucket is just that day.
	w := owner.Do("GET", base+"?from=2026-03-08&to=2026-03-12&granularity=weekly", nil).Must(t, 200)
	if w.Str("periods.0.periodEnd") != "2026-03-08" || w.Str("periods.1.periodStart") != "2026-03-09" || w.Str("periods.1.periodEnd") != "2026-03-12" {
		t.Fatalf("unexpected weekly buckets: %s", w.Raw)
	}
	if w.Num("periods.1.occupiedRoomNights") != 3 || money(w, "periods.1.lodgingRevenue") != 41000 || money(w, "periods.1.adr") != 13667 {
		t.Fatalf("unexpected weekly totals: %v", testutil.Get(w.Body, "periods.1"))
	}
	m := owner.Do("GET", base+"?from=2026-02-20&to=2026-03-12&granularity=monthly", nil).Must(t, 200)
	if m.Str("periods.0.periodEnd") != "2026-02-28" || m.Str("periods.1.periodStart") != "2026-03-01" {
		t.Fatalf("unexpected monthly buckets: %s", m.Raw)
	}

	// Validation.
	owner.Do("GET", base+"?from=2026-03-12&to=2026-03-08", nil).Must(t, 422)
	owner.Do("GET", base+"?from=2026-01-01&to=2027-01-02", nil).Must(t, 422)
	owner.Do("GET", base+"?from=2026-03-01&to=2026-03-02&granularity=hourly", nil).Must(t, 422)
	owner.Do("GET", base+"?to=2026-03-02", nil).Must(t, 422)
}

func TestReportPermissions(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newReportFixture(t, e)
	base := "/properties/" + f.property + "/reports/dashboard?from=2026-03-08&to=2026-03-12"

	// reports.read without reports.financial: occupancy metrics only, money fields null.
	ops := e.Login(f.opsEmail, "correct-horse-battery")
	r := ops.Do("GET", base, nil).Must(t, 200)
	if r.Num("totals.occupiedRoomNights") != 3 {
		t.Fatalf("unexpected totals: %s", r.Raw)
	}
	for _, k := range []string{"lodgingRevenue", "feesTotal", "taxTotal", "paymentsCollected", "cashRefunds", "adr", "revpar"} {
		if v := testutil.Get(r.Body, "totals."+k); v != nil {
			t.Fatalf("expected %s to be null without reports.financial, got %v", k, v)
		}
	}
	// Assigned property but no reports.read: 403.
	desk := e.Login(f.noRepEmail, "correct-horse-battery")
	desk.Do("GET", base, nil).Must(t, 403)
	desk.Do("GET", "/properties/"+f.property+"/reports/operations", nil).Must(t, 403)
	// Unassigned property: 404 even with reports.read.
	ops.Do("GET", "/properties/"+f.other+"/reports/dashboard?from=2026-03-08&to=2026-03-12", nil).Must(t, 404)
	// Another tenant cannot see the property at all.
	e.Anon().Do("GET", base, nil).Must(t, 401)
}

func TestReportOperationsSnapshot(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newReportFixture(t, e)
	owner := e.Login(f.ownerEmail, "correct-horse-battery")
	r := owner.Do("GET", "/properties/"+f.property+"/reports/operations?date=2026-03-10", nil).Must(t, 200)
	// 03-10: R2 arrives (confirmed); R1 is checked_out so not in-house; 103 is blocked; 102 holds a
	// confirmed allocation; 101's completed allocation no longer blocks; 104 is inactive: only 101 is available.
	if r.Str("businessDate") != "2026-03-10" || r.Num("arrivals") != 1 || r.Num("inHouse") != 0 ||
		r.Num("outOfServiceRooms") != 1 || r.Num("availableRooms") != 1 {
		t.Fatalf("unexpected operations snapshot: %s", r.Raw)
	}
	// Default date is the property-local business date of the test clock (2026-03-02).
	d := owner.Do("GET", "/properties/"+f.property+"/reports/operations", nil).Must(t, 200)
	if d.Str("businessDate") != "2026-03-02" || d.Num("availableRooms") != 3 {
		t.Fatalf("unexpected default snapshot: %s", d.Raw)
	}
}
