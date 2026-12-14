package integration_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/migrate"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// TestPolicyMigrationOnPopulatedDatabase migrates to 0007, writes POC-era data (an in-flight hold,
// a future booking with tax, an issued invoice, a captured payment with a partial refund), applies
// 0008, and verifies the legacy baseline, pinning, sequence continuity, and preserved amounts. It
// then drives the API on the migrated data and checks 0008 rolls back and re-applies cleanly.
func TestPolicyMigrationOnPopulatedDatabase(t *testing.T) {
	ctx := context.Background()
	name := testutil.CreateDatabase(t)
	full := testutil.Migrator(t, name)
	pre := &migrate.Runner{Conn: full.Conn, Migrations: full.Migrations[:7]}
	if _, err := pre.Up(ctx); err != nil {
		t.Fatalf("migrate to 0007: %v", err)
	}
	T, P, rt, room1, room2, guest := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	res, line, folio, hold := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	identity, membership, role, invoice := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pay, refund := uuid.New(), uuid.New()
	token, hash := ids.Token()
	pwHash, _ := auth.HashPassword("correct-horse-battery")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := full.Conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, sql)
		}
	}
	exec(`INSERT INTO tenants (id, name, slug) VALUES ($1, 'Legacy Hotels', 'legacy')`, T)
	exec(`INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, 'owner@legacy.test', 'owner@legacy.test', $2, 'Owner')`, identity, pwHash)
	exec(`INSERT INTO memberships (tenant_id, id, identity_id) VALUES ($1, $2, $3)`, T, membership, identity)
	exec(`INSERT INTO roles (tenant_id, id, name, is_system) VALUES ($1, $2, 'Owner', true)`, T, role)
	exec(`INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, code FROM permissions`, T, role)
	exec(`INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ($1, $2, $3)`, T, membership, role)
	exec(`INSERT INTO properties (tenant_id, id, name, slug, status, timezone, currency, tax_rate_bps) VALUES ($1, $2, 'Legacy Inn', 'legacy-inn', 'published', 'America/New_York', 'USD', 1000)`, T, P)
	exec(`INSERT INTO room_types (tenant_id, property_id, id, code, name, max_adults, max_occupancy, base_rate_minor) VALUES ($1, $2, $3, 'STD', 'Standard', 2, 2, 10000)`, T, P, rt)
	exec(`INSERT INTO rooms (tenant_id, property_id, id, room_type_id, number) VALUES ($1, $2, $3, $5, '101'), ($1, $2, $4, $5, '102')`, T, P, room1, room2, rt)
	exec(`INSERT INTO guests (tenant_id, id, created_property_id, first_name, last_name, email, email_normalized) VALUES ($1, $2, $3, 'Grace', 'Hopper', 'grace@example.com', 'grace@example.com')`, T, guest, P)
	// Future booking: 2 nights at 10,000 + 1,000 tax, posted at confirmation.
	exec(`INSERT INTO reservations (tenant_id, property_id, id, booking_reference, source, status, arrival, departure, adults, primary_guest_id, currency,
		room_total_minor, tax_total_minor, grand_total_minor, original_total_minor) VALUES ($1, $2, $3, 'HB-LEGA-CY01-0001', 'phone', 'confirmed', '2026-03-10', '2026-03-12', 1, $4, 'USD', 20000, 2000, 22000, 22000)`, T, P, res, guest)
	exec(`INSERT INTO reservation_guests (tenant_id, property_id, reservation_id, guest_id, is_primary) VALUES ($1, $2, $3, $4, true)`, T, P, res, guest)
	exec(`INSERT INTO reservation_lines (tenant_id, property_id, id, reservation_id, line_no, room_type_id, adults) VALUES ($1, $2, $3, $4, 1, $5, 1)`, T, P, line, res, rt)
	exec(`INSERT INTO room_allocations (tenant_id, property_id, id, room_id, reservation_id, reservation_line_id, line_no, stay, status) VALUES ($1, $2, $3, $4, $5, $6, 1, '[2026-03-10,2026-03-12)', 'confirmed')`, T, P, uuid.New(), room1, res, line)
	exec(`INSERT INTO folios (tenant_id, property_id, id, reservation_id, guest_id, currency) VALUES ($1, $2, $3, $4, $5, 'USD')`, T, P, folio, res, guest)
	var entries []uuid.UUID
	for _, night := range []string{"2026-03-10", "2026-03-11"} {
		price, charge, tax := uuid.New(), uuid.New(), uuid.New()
		exec(`INSERT INTO nightly_prices (tenant_id, property_id, id, reservation_id, reservation_line_id, night, currency, rate_minor, tax_minor, rate_source)
			VALUES ($1, $2, $3, $4, $5, $6, 'USD', 10000, 1000, 'base')`, T, P, price, res, line, night)
		exec(`INSERT INTO folio_entries (tenant_id, property_id, id, folio_id, entry_type, category, reservation_line_id, nightly_price_id, amount_minor, currency, business_date, description)
			VALUES ($1, $2, $3, $4, 'charge', 'room', $5, $6, 10000, 'USD', $7, 'Room 1'), ($1, $2, $8, $4, 'charge', 'tax', $5, $6, 1000, 'USD', $7, 'Tax')`,
			T, P, charge, folio, line, price, night, tax)
		entries = append(entries, charge, tax)
	}
	// Captured payment of 22,000 with a partial refund of 5,000.
	exec(`INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider, provider_operation_id, purpose, business_date)
		VALUES ($1, $2, $3, $4, 'capture', 'cash', 'succeeded', 22000, 'USD', 'manual', $5, 'payment', '2026-03-01')`, T, P, pay, folio, "op_"+pay.String())
	exec(`INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider, provider_operation_id, original_payment_id, purpose, business_date)
		VALUES ($1, $2, $3, $4, 'refund', 'cash', 'succeeded', 5000, 'USD', 'manual', $5, $6, 'refund', '2026-03-01')`, T, P, refund, folio, "op_"+refund.String(), pay)
	exec(`INSERT INTO folio_entries (tenant_id, property_id, id, folio_id, entry_type, category, payment_operation_id, amount_minor, currency, business_date, description)
		VALUES ($1, $2, $3, $4, 'payment', 'payment', $5, 22000, 'USD', '2026-03-01', 'Cash'), ($1, $2, $6, $4, 'refund', 'payment', $7, 5000, 'USD', '2026-03-01', 'Refund')`,
		T, P, uuid.New(), folio, pay, uuid.New(), refund)
	// Issued invoice INV-000001 (sequence continues at 2).
	exec(`INSERT INTO document_sequences (tenant_id, property_id, kind, next_value) VALUES ($1, $2, 'invoice', 2)`, T, P)
	exec(`INSERT INTO invoices (tenant_id, property_id, id, folio_id, sequence, invoice_number, currency, charges_minor, credits_minor, tax_minor, total_minor, paid_minor, balance_minor, bill_to, business_date)
		VALUES ($1, $2, $3, $4, 1, 'INV-000001', 'USD', 22000, 0, 2000, 22000, 17000, 5000, '{"guestName": "Grace Hopper"}', '2026-03-01')`, T, P, invoice, folio)
	for i, entry := range entries {
		exec(`INSERT INTO invoice_lines (tenant_id, property_id, invoice_id, id, line_no, entry_id, entry_type, category, description, business_date, amount_minor)
			VALUES ($1, $2, $3, $4, $5, $6, 'charge', 'room', 'line', '2026-03-10', 1)`, T, P, invoice, uuid.New(), i+1, entry)
	}
	// In-flight hold (quote stored in the pre-0008 format, without tax inputs).
	quote := fmt.Sprintf(`{"lines": [{"LineNo": 1, "RoomTypeID": "%s", "RatePlanID": null, "Adults": 1, "Children": 0, "BaseRate": 10000,
		"Nights": [{"Date": "2026-03-20T00:00:00Z", "RateMinor": 10000, "DiscountMinor": 0, "TaxMinor": 1000, "Source": "base"}]}],
		"totals": {"Room": 10000, "Discount": 0, "Fee": 0, "Tax": 1000, "Grand": 11000}}`, rt)
	exec(`INSERT INTO holds (tenant_id, property_id, id, token_hash, arrival, departure, adults, currency, quote, total_minor, expires_at)
		VALUES ($1, $2, $3, $4, '2026-03-20', '2026-03-21', 1, 'USD', $5, 11000, '2026-03-02T15:10:00Z')`, T, P, hold, hash, quote)
	exec(`INSERT INTO room_allocations (tenant_id, property_id, id, room_id, hold_id, line_no, stay, status) VALUES ($1, $2, $3, $4, $5, 1, '[2026-03-20,2026-03-21)', 'held')`, T, P, uuid.New(), room2, hold)
	snapshot := `SELECT md5(string_agg(concat_ws('|', id, invoice_number, sequence, charges_minor, credits_minor, tax_minor, total_minor, paid_minor, balance_minor, issued_at), ',' ORDER BY id)) FROM invoices`
	entriesHash := `SELECT md5(string_agg(concat_ws('|', id, entry_type, category, amount_minor, business_date), ',' ORDER BY id)) FROM folio_entries`
	var invBefore, entBefore string
	_ = full.Conn.QueryRow(ctx, snapshot).Scan(&invBefore)
	_ = full.Conn.QueryRow(ctx, entriesHash).Scan(&entBefore)

	if n, err := full.Up(ctx); err != nil || n != len(full.Migrations)-7 {
		t.Fatalf("apply 0008 on populated database: %d %v", n, err)
	}
	e := testutil.Attach(t, name, "", nil)
	q := func(sql string, args ...any) int64 { t.Helper(); return e.QueryInt(sql, args...) }
	if q(`SELECT count(*) FROM policy_versions WHERE property_id = $1 AND is_legacy AND status = 'published' AND version_no = 1`, P) != 1 ||
		q(`SELECT count(*) FROM property_policy_settings WHERE property_id = $1 AND NOT enabled`, P) != 1 {
		t.Fatal("legacy baseline and inactive settings expected")
	}
	if q(`SELECT count(*) FROM holds h JOIN policy_versions v ON v.id = h.policy_version_id AND v.is_legacy WHERE h.id = $1`, hold) != 1 ||
		q(`SELECT count(*) FROM reservations r JOIN policy_versions v ON v.id = r.policy_version_id AND v.is_legacy
		   WHERE r.id = $1 AND (r.agreed_terms->>'backfilled')::boolean AND (r.agreed_terms->'tax'->>'rateBps')::int = 1000`, res) != 1 {
		t.Fatal("hold and reservation must be pinned to the legacy version with backfilled terms")
	}
	if q(`SELECT count(*) FROM nightly_prices WHERE tax_rate_bps IS NULL AND tax_mode IS NULL`) != 2 {
		t.Fatal("historical tax inputs stay NULL (not reconstructed)")
	}
	if q(`SELECT next_value FROM document_sequences WHERE property_id = $1 AND kind = 'invoice'`, P) != 2 ||
		q(`SELECT count(*) FROM invoices WHERE policy_version_id IS NULL AND numbering IS NULL AND tax_breakdown IS NULL`) != 1 {
		t.Fatal("document sequences and issued invoices must be untouched")
	}
	if q(`SELECT count(*) FROM role_permissions WHERE role_id = $1 AND permission_code LIKE 'policies.%'`, role) != 3 {
		t.Fatal("existing Owner roles receive the policy permissions")
	}
	var invAfter, entAfter string
	_ = full.Conn.QueryRow(ctx, snapshot).Scan(&invAfter)
	_ = full.Conn.QueryRow(ctx, entriesHash).Scan(&entAfter)
	if invAfter != invBefore || entAfter != entBefore {
		t.Fatal("issued invoices and posted entries must be preserved exactly")
	}

	// The migrated data works through the API with legacy behaviour.
	owner := e.Login("owner@legacy.test", "correct-horse-battery")
	h := &testutil.Hotel{ID: P.String(), Slug: "legacy-inn"}
	ov := owner.Do("GET", h.Base()+"/policies", nil).Must(t, 200)
	if testutil.Get(ov.Body, "appliesToNewBookings.isLegacy") != true || ov.Num("current.rules.tax.rateBps") != 1000 {
		t.Fatalf("unexpected overview: %s", ov.Raw)
	}
	bk := book(t, e, h, token, "migrated-hold-01", nil)
	if testutil.Get(bk.Body, "agreedTerms.legacy") != true || bk.Num("confirmedTotal.amountMinor") != 11000 {
		t.Fatalf("in-flight hold must book with its quote and legacy terms: %s", bk.Raw)
	}
	inv := owner.Do("POST", h.Base()+"/folios/"+folio.String()+"/invoices", map[string]any{}).Must(t, 201)
	if inv.Str("invoiceNumber") != "INV-000002" || inv.Num("taxBreakdown.0.tax.amountMinor") != 2000 || testutil.Get(inv.Body, "taxBreakdown.0.unattributed") != true {
		t.Fatalf("numbering must continue and pre-0008 tax is unattributed: %s", inv.Raw)
	}
	cn := owner.Do("POST", h.Base()+"/reservations/"+res.String()+"/cancel", map[string]any{"reason": "migrated booking"}).Must(t, 200)
	// Legacy cancellation: all 22,000 credited; 17,000 net collected stays as a credit balance for a refund.
	if cn.Num("balanceDue.amountMinor") != -17000 || testutil.Get(cn.Body, "agreedTerms.backfilled") != true {
		t.Fatalf("legacy cancellation on migrated booking: %s", cn.Raw)
	}

	// 0008 rolls back and re-applies on the populated database.
	if _, err := full.Down(ctx, 1); err != nil {
		t.Fatalf("down 0008: %v", err)
	}
	if _, err := full.Up(ctx); err != nil {
		t.Fatalf("re-apply 0008: %v", err)
	}
	if q(`SELECT count(*) FROM reservations WHERE policy_version_id IS NULL`) != 0 {
		t.Fatal("re-applied migration must pin every reservation")
	}
}
