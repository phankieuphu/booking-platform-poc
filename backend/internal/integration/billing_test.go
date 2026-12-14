package integration_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// billingFixture is a property with one folio carrying two posted room charges (10000 + 12000 USD
// minor units), created directly in SQL so the tests do not depend on reservation request shapes.
type billingFixture struct {
	e       *testutil.Env
	b       *testutil.Business
	h       *testutil.Hotel
	folioID string
	charges []string
}

func newBillingFixture(t *testing.T, e *testutil.Env, slug string) *billingFixture {
	t.Helper()
	b := sqlBusiness(t, e, slug)
	f := &billingFixture{e: e, b: b, h: sqlProperty(e, b, slug+"-inn")}
	f.folioID = f.addFolio(t, "Grace", "Hopper")
	return f
}

// sqlBusiness provisions a tenant with an all-permission owner and a bearer session directly in
// SQL, independent of the registration and session API shapes.
func sqlBusiness(t *testing.T, e *testutil.Env, slug string) *testutil.Business {
	t.Helper()
	tenant, identity, role, membership := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	e.Exec(`INSERT INTO tenants (id, name, slug) VALUES ($1, $2, $3)`, tenant, slug+" Hotels", slug)
	e.Exec(`INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $2, 'x', 'Owner')`,
		identity, "owner@"+slug+".test")
	e.Exec(`INSERT INTO roles (tenant_id, id, name, is_system) VALUES ($1, $2, 'Owner', true)`, tenant, role)
	e.Exec(`INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, code FROM permissions`, tenant, role)
	e.Exec(`INSERT INTO memberships (tenant_id, id, identity_id) VALUES ($1, $2, $3)`, tenant, membership, identity)
	e.Exec(`INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ($1, $2, $3)`, tenant, membership, role)
	token, hash := ids.Token()
	e.Exec(`INSERT INTO sessions (id, token_hash, identity_id, tenant_id, kind, csrf_token, expires_at)
		VALUES ($1, $2, $3, $4, 'staff', 'csrf', now() + interval '1 day')`, uuid.New(), hash, identity, tenant)
	return &testutil.Business{TenantID: tenant.String(), Owner: &testutil.Client{Env: e, Token: token}, Email: "owner@" + slug + ".test"}
}

// sqlProperty creates a published UTC/USD property for the business.
func sqlProperty(e *testutil.Env, b *testutil.Business, slug string) *testutil.Hotel {
	id := uuid.New()
	e.Exec(`INSERT INTO properties (tenant_id, id, name, slug, status, timezone, currency) VALUES ($1, $2, $3, $3, 'published', 'UTC', 'USD')`,
		b.TenantID, id, slug)
	return &testutil.Hotel{ID: id.String(), Slug: slug, Currency: "USD"}
}

// addFolio inserts a guest, reservation, folio, and two room charges; returns the folio id.
func (f *billingFixture) addFolio(t *testing.T, first, last string) string {
	t.Helper()
	guest, res, folio := uuid.New(), uuid.New(), uuid.New()
	ref := "HB-" + guest.String()[:4] + "-" + res.String()[:4]
	f.e.Exec(`INSERT INTO guests (tenant_id, id, created_property_id, first_name, last_name, email, email_normalized)
		VALUES ($1, $2, $3, $4, $5, 'guest@example.com', 'guest@example.com')`, f.b.TenantID, guest, f.h.ID, first, last)
	f.e.Exec(`INSERT INTO reservations (tenant_id, property_id, id, booking_reference, source, status, arrival, departure, adults,
		primary_guest_id, currency, room_total_minor, grand_total_minor, policy_version_id, agreed_terms)
		VALUES ($1, $2, $3, $4, 'walk_in', 'confirmed', '2026-03-02', '2026-03-04', 1, $5, 'USD', 22000, 22000,
		  (SELECT id FROM policy_versions WHERE property_id = $2 AND is_legacy), '{}')`,
		f.b.TenantID, f.h.ID, res, ref, guest)
	f.e.Exec(`INSERT INTO folios (tenant_id, property_id, id, reservation_id, guest_id, currency) VALUES ($1, $2, $3, $4, $5, 'USD')`,
		f.b.TenantID, f.h.ID, folio, res, guest)
	for i, amt := range []int64{10000, 12000} {
		id := uuid.New()
		f.e.Exec(`INSERT INTO folio_entries (tenant_id, property_id, id, folio_id, entry_type, category, amount_minor, currency, business_date, description)
			VALUES ($1, $2, $3, $4, 'charge', 'room', $5, 'USD', $6::date, $7)`,
			f.b.TenantID, f.h.ID, id, folio, amt, fmt.Sprintf("2026-03-0%d", i+2), fmt.Sprintf("Room night %d", i+1))
		f.charges = append(f.charges, id.String())
	}
	return folio.String()
}

func (f *billingFixture) base() string { return f.h.Base() }

func (f *billingFixture) pay(key string, body map[string]any) testutil.Resp {
	return f.b.Owner.Do("POST", f.base()+"/folios/"+f.folioID+"/payments", body, "Idempotency-Key", key)
}

func cash(amount int64) map[string]any {
	return map[string]any{"amountMinor": amount, "currency": "USD", "method": "cash"}
}

func TestBillingCashPaymentAndReceipt(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "cashco")
	r := f.pay("cash-key-0001", cash(5000)).Must(t, 201)
	if r.Str("status") != "captured" || r.Str("method") != "cash" || r.Num("amount.amountMinor") != 5000 || r.Str("receiptId") == "" {
		t.Fatalf("unexpected payment: %s", r.Raw)
	}
	rc := f.b.Owner.Do("GET", f.base()+"/receipts/"+r.Str("receiptId"), nil).Must(t, 200)
	if rc.Str("receiptNumber") != "RCT-000001" || rc.Str("paymentId") != r.Str("paymentId") || rc.Str("guestName") != "Grace Hopper" || rc.Str("kind") != "payment" {
		t.Fatalf("unexpected receipt: %s", rc.Raw)
	}
	fo := f.b.Owner.Do("GET", f.base()+"/folios/"+f.folioID, nil).Must(t, 200)
	if fo.Num("balanceDue.amountMinor") != 17000 || fo.Num("chargesTotal.amountMinor") != 22000 || fo.Str("status") != "open" ||
		fo.Str("entries.0.kind") != "room_charge" || fo.Str("payments.0.paymentId") != r.Str("paymentId") {
		t.Fatalf("unexpected folio: %s", fo.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM reservations WHERE payment_status = 'partially_paid'`); n != 1 {
		t.Fatalf("reservation payment status not refreshed")
	}
	f.pay("cash-key-0002", cash(17000)).Must(t, 201)
	list := f.b.Owner.Do("GET", f.base()+"/folios?status=settled", nil).Must(t, 200)
	if list.Str("items.0.folioId") != f.folioID {
		t.Fatalf("expected the settled folio: %s", list.Raw)
	}
	f.b.Owner.Do("GET", f.base()+"/folios?status=open", nil).Must(t, 200)
	// Validation and currency checks.
	f.pay("cash-key-0003", map[string]any{"amountMinor": 100, "currency": "EUR", "method": "cash"}).Must(t, 422)
	f.pay("cash-key-0004", map[string]any{"amountMinor": 0, "currency": "USD", "method": "cash"}).Must(t, 422)
}

func TestBillingSimulatedPayments(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "simco")
	sim := func(token string, amount int64) map[string]any {
		return map[string]any{"amountMinor": amount, "currency": "USD", "method": "simulated_online", "simulatorToken": token}
	}
	ok := f.pay("sim-approve-01", sim("sim_approve", 1000)).Must(t, 201)
	if ok.Str("status") != "captured" || ok.Str("providerOperationId") == "" {
		t.Fatalf("unexpected approve: %s", ok.Raw)
	}

	async := f.pay("sim-async-0001", sim("sim_async_approve", 2000)).Must(t, 202)
	opID := async.Str("operationId")
	if async.Str("status") != "pending" || async.Str("statusUrl") != "/api/v1/properties/"+f.h.ID+"/payment-operations/"+opID {
		t.Fatalf("unexpected async: %s", async.Raw)
	}
	st := f.b.Owner.Do("GET", f.base()+"/payment-operations/"+opID, nil).Must(t, 200)
	if st.Str("status") != "pending" || st.Str("result.status") != "pending" {
		t.Fatalf("expected pending: %s", st.Raw)
	}
	if code, body := publicOperation(t, e, opID); code != 200 || !strings.Contains(body, `"status":"pending"`) || strings.Contains(body, "amount") {
		t.Fatalf("unexpected public status %d: %s", code, body)
	}
	if code, _ := publicOperation(t, e, uuid.NewString()); code != 404 {
		t.Fatalf("unknown operation should be 404, got %d", code)
	}
	tenant := uuid.MustParse(f.b.TenantID)
	for i := 0; i < 2; i++ { // processing twice is harmless
		if err := e.Payments.Process(context.Background(), tenant, uuid.MustParse(opID)); err != nil {
			t.Fatalf("process: %v", err)
		}
	}
	st = f.b.Owner.Do("GET", f.base()+"/payment-operations/"+opID, nil).Must(t, 200)
	if st.Str("status") != "succeeded" || st.Str("result.status") != "captured" {
		t.Fatalf("expected succeeded: %s", st.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE payment_operation_id = $1`, opID); n != 1 {
		t.Fatalf("expected exactly one payment entry, got %d", n)
	}
	// A replay after completion now reports the payment record.
	f.pay("sim-async-0001", sim("sim_async_approve", 2000)).Must(t, 201)

	dec := f.pay("sim-decline-01", sim("sim_decline", 3000)).Must(t, 202)
	if dec.Str("status") != "failed" || dec.Str("error.code") != "PAYMENT_DECLINED" || dec.Str("result.status") != "failed" {
		t.Fatalf("unexpected decline: %s", dec.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE payment_operation_id = $1`, dec.Str("operationId")); n != 0 {
		t.Fatal("declined payment must not post")
	}
	f.pay("sim-bad-token1", sim("tok_unknown", 100)).Must(t, 422)
	f.pay("cash-with-tok1", map[string]any{"amountMinor": 100, "currency": "USD", "method": "cash", "simulatorToken": "sim_approve"}).Must(t, 422)
}

func TestBillingPaymentIdempotency(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "idemco")
	first := f.pay("idem-key-0001", cash(4000)).Must(t, 201)
	again := f.pay("idem-key-0001", cash(4000)).Must(t, 201)
	if again.Str("paymentId") != first.Str("paymentId") {
		t.Fatal("replay must return the original payment")
	}
	f.pay("idem-key-0001", cash(4001)).Must(t, 409)
	if f.pay("idem-key-0001", cash(4001)).Str("code") != "IDEMPOTENCY_KEY_REUSED" {
		t.Fatal("expected IDEMPOTENCY_KEY_REUSED")
	}
	missing := f.b.Owner.Do("POST", f.base()+"/folios/"+f.folioID+"/payments", cash(10)).Must(t, 400)
	if missing.Str("code") != "IDEMPOTENCY_KEY_REQUIRED" {
		t.Fatalf("unexpected: %s", missing.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); n != 1 {
		t.Fatalf("expected one payment entry, got %d", n)
	}

	// 20 concurrent identical submissions with one key post exactly once.
	var wg sync.WaitGroup
	statuses := make([]int, 20)
	paymentIDs := make([]string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := f.pay("idem-concurrent-1", cash(1500))
			statuses[i], paymentIDs[i] = r.Status, r.Str("paymentId")
		}(i)
	}
	wg.Wait()
	for i := range statuses {
		if statuses[i] != 201 || paymentIDs[i] != paymentIDs[0] {
			t.Fatalf("request %d: status %d payment %s (first %s)", i, statuses[i], paymentIDs[i], paymentIDs[0])
		}
	}
	if n := e.QueryInt(`SELECT count(*) FROM payment_operations WHERE amount_minor = 1500`); n != 1 {
		t.Fatalf("expected one operation, got %d", n)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); n != 2 {
		t.Fatalf("expected two payment entries in total, got %d", n)
	}
}

func TestBillingRefunds(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "refundco")
	pay := f.pay("refund-pay-001", cash(10000)).Must(t, 201)
	pid := pay.Str("paymentId")
	refund := func(key string, amount int64) testutil.Resp {
		return f.b.Owner.Do("POST", f.base()+"/payments/"+pid+"/refunds",
			map[string]any{"amountMinor": amount, "currency": "USD", "reason": "guest request"}, "Idempotency-Key", key)
	}
	r1 := refund("refund-key-001", 3000).Must(t, 201)
	if r1.Str("status") != "succeeded" || r1.Str("paymentId") != pid || r1.Num("amount.amountMinor") != 3000 {
		t.Fatalf("unexpected refund: %s", r1.Raw)
	}
	refund("refund-key-001", 3000).Must(t, 201) // replay
	refund("refund-key-002", 5000).Must(t, 201)
	over := refund("refund-key-003", 2001).Must(t, 409)
	if over.Str("code") != "REFUND_EXCEEDS_CAPTURED" || over.Num("refundableMinor") != 2000 {
		t.Fatalf("unexpected: %s", over.Raw)
	}
	fo := f.b.Owner.Do("GET", f.base()+"/folios/"+f.folioID, nil).Must(t, 200)
	if fo.Str("payments.0.status") != "partially_refunded" || fo.Num("payments.0.refundedTotal.amountMinor") != 8000 ||
		len(testutil.Get(fo.Body, "refunds").([]any)) != 2 || fo.Num("refundsTotal.amountMinor") != 8000 {
		t.Fatalf("unexpected folio: %s", fo.Raw)
	}
	rr := f.b.Owner.Do("GET", f.base()+"/receipts/"+r1.Str("receiptId"), nil).Must(t, 200)
	if rr.Str("kind") != "refund" || rr.Str("paymentId") != pid {
		t.Fatalf("unexpected refund receipt: %s", rr.Raw)
	}

	// Concurrent refunds of 30% each against a fresh payment: at most three fit.
	pay2 := f.pay("refund-pay-002", cash(10000)).Must(t, 201)
	pid = pay2.Str("paymentId")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, conflicts := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := refund(fmt.Sprintf("refund-conc-%03d", i), 3000)
			mu.Lock()
			defer mu.Unlock()
			switch r.Status {
			case 201:
				ok++
			case 409:
				conflicts++
			default:
				t.Errorf("unexpected status %d: %s", r.Status, r.Raw)
			}
		}(i)
	}
	wg.Wait()
	if ok != 3 || conflicts != 7 {
		t.Fatalf("expected 3 refunds and 7 conflicts, got %d and %d", ok, conflicts)
	}
	if sum := e.QueryInt(`SELECT coalesce(sum(amount_minor), 0) FROM payment_operations WHERE original_payment_id = $1`, pid); sum > 10000 {
		t.Fatalf("refunds exceed captured: %d", sum)
	}
}

func TestBillingChargesAndCredits(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "chargeco")
	post := func(body map[string]any) testutil.Resp {
		return f.b.Owner.Do("POST", f.base()+"/folios/"+f.folioID+"/charges", body)
	}
	fee := post(map[string]any{"kind": "service_charge", "description": "Minibar", "businessDate": "2026-03-02", "amountMinor": 1500, "currency": "USD"}).Must(t, 201)
	if fee.Num("chargesTotal.amountMinor") != 23500 {
		t.Fatalf("unexpected: %s", fee.Raw)
	}
	// A 15000 discount spans both room charges in business-date order.
	d := post(map[string]any{"kind": "room_discount", "description": "Loyalty", "businessDate": "2026-03-02", "amountMinor": 15000, "currency": "USD"}).Must(t, 201)
	if d.Num("chargesTotal.amountMinor") != 8500 {
		t.Fatalf("unexpected after discount: %s", d.Raw)
	}
	kinds := map[string]int64{}
	for _, raw := range testutil.Get(d.Body, "entries").([]any) {
		en := raw.(map[string]any)
		kinds[en["kind"].(string)] += int64(testutil.Get(en, "amount.amountMinor").(float64))
	}
	if kinds["room_discount"] != -15000 || kinds["room_charge"] != 22000 || kinds["service_charge"] != 1500 {
		t.Fatalf("unexpected kinds %v", kinds)
	}
	// Only 7000 of room charges remain uncredited.
	over := post(map[string]any{"kind": "room_credit", "description": "Too much", "businessDate": "2026-03-02", "amountMinor": 7001, "currency": "USD"}).Must(t, 409)
	if over.Str("code") != "CREDIT_EXCEEDS_CHARGE" {
		t.Fatalf("unexpected: %s", over.Raw)
	}
	post(map[string]any{"kind": "room_credit", "description": "One night", "businessDate": "2026-03-02", "amountMinor": 7000,
		"currency": "USD", "appliesToEntryId": f.charges[1]}).Must(t, 201)
	post(map[string]any{"kind": "room_credit", "description": "Again", "businessDate": "2026-03-02", "amountMinor": 1,
		"currency": "USD", "appliesToEntryId": f.charges[1]}).Must(t, 409)
	post(map[string]any{"kind": "fee", "description": "x", "businessDate": "2026-03-02", "amountMinor": 1, "currency": "EUR"}).Must(t, 422)
	post(map[string]any{"kind": "bogus", "description": "x", "businessDate": "2026-03-02", "amountMinor": 1, "currency": "USD"}).Must(t, 422)
	if n := e.QueryInt(`SELECT count(*) FROM audit_events WHERE action = 'folio.entry_posted'`); n != 3 {
		t.Fatalf("expected 3 audited postings, got %d", n)
	}
}

func TestBillingInvoices(t *testing.T) {
	e := testutil.NewEnv(t)
	f := newBillingFixture(t, e, "invco")
	e.Exec(`UPDATE tenants SET settings = settings || '{"invoiceFooterText": "Thank you"}'::jsonb`)
	f.pay("inv-pay-00001", cash(5000)).Must(t, 201)
	inv := f.b.Owner.Do("POST", f.base()+"/folios/"+f.folioID+"/invoices", map[string]any{}).Must(t, 201)
	if inv.Str("invoiceNumber") != "INV-000001" || inv.Num("total.amountMinor") != 22000 || inv.Num("balanceDue.amountMinor") != 17000 ||
		inv.Str("guestName") != "Grace Hopper" || inv.Str("footerText") != "Thank you" || inv.Str("status") != "issued" ||
		len(testutil.Get(inv.Body, "lines").([]any)) != 2 || inv.Num("lines.0.quantity") != 1 || inv.Str("businessDate") != "2026-03-02" {
		t.Fatalf("unexpected invoice: %s", inv.Raw)
	}
	other := f.addFolio(t, "Alan", "Turing")
	inv2 := f.b.Owner.Do("POST", f.base()+"/folios/"+other+"/invoices", map[string]any{}).Must(t, 201)
	if inv2.Str("invoiceNumber") != "INV-000002" {
		t.Fatalf("expected sequential numbering: %s", inv2.Raw)
	}
	got := f.b.Owner.Do("GET", f.base()+"/invoices/"+inv.Str("invoiceId"), nil).Must(t, 200)
	if got.Str("invoiceNumber") != "INV-000001" || got.Str("lines.0.lineId") == "" {
		t.Fatalf("unexpected: %s", got.Raw)
	}
	list := f.b.Owner.Do("GET", f.base()+"/invoices?folioId="+f.folioID, nil).Must(t, 200)
	if len(testutil.Get(list.Body, "items").([]any)) != 1 {
		t.Fatalf("unexpected list: %s", list.Raw)
	}
	fo := f.b.Owner.Do("GET", f.base()+"/folios/"+f.folioID, nil).Must(t, 200)
	if fo.Str("invoices.0.invoiceNumber") != "INV-000001" {
		t.Fatalf("folio should list its invoice: %s", fo.Raw)
	}
	// A second property of the same tenant numbers independently.
	h2 := sqlProperty(e, f.b, "invco-annex")
	f2 := &billingFixture{e: e, b: f.b, h: h2}
	f2.folioID = f2.addFolio(t, "Ada", "Byron")
	inv3 := f.b.Owner.Do("POST", h2.Base()+"/folios/"+f2.folioID+"/invoices", map[string]any{}).Must(t, 201)
	if inv3.Str("invoiceNumber") != "INV-000001" {
		t.Fatalf("expected per-property numbering: %s", inv3.Raw)
	}
	if n := e.QueryInt(`SELECT count(DISTINCT (property_id, invoice_number)) FROM invoices`); n != 3 {
		t.Fatalf("invoice numbers must be unique per property")
	}
	// The folio of one property is not reachable through another property.
	f.b.Owner.Do("GET", h2.Base()+"/folios/"+f.folioID, nil).Must(t, 404)
}

func TestBillingCrossTenantIsolation(t *testing.T) {
	e := testutil.NewEnv(t)
	a := newBillingFixture(t, e, "alpha")
	bfx := newBillingFixture(t, e, "beta")
	payA := a.pay("iso-pay-00001", cash(1000)).Must(t, 201)
	// Through tenant B's own property, tenant A's identifiers are invisible.
	bfx.b.Owner.Do("GET", bfx.base()+"/folios/"+a.folioID, nil).Must(t, 404)
	bfx.b.Owner.Do("GET", bfx.base()+"/receipts/"+payA.Str("receiptId"), nil).Must(t, 404)
	bfx.b.Owner.Do("GET", bfx.base()+"/payment-operations/"+payA.Str("paymentId"), nil).Must(t, 404)
	bfx.b.Owner.Do("POST", bfx.base()+"/payments/"+payA.Str("paymentId")+"/refunds",
		map[string]any{"amountMinor": 1, "currency": "USD", "reason": "x"}, "Idempotency-Key", "iso-refund-001").Must(t, 404)
	bfx.b.Owner.Do("POST", bfx.base()+"/folios/"+a.folioID+"/payments", cash(1), "Idempotency-Key", "iso-pay-00002").Must(t, 404)
	// And tenant A's property itself is not accessible to tenant B.
	bfx.b.Owner.Do("GET", a.base()+"/folios/"+a.folioID, nil).Must(t, 404)
	list := bfx.b.Owner.Do("GET", bfx.base()+"/folios", nil).Must(t, 200)
	if len(testutil.Get(list.Body, "items").([]any)) != 1 || list.Str("items.0.folioId") != bfx.folioID {
		t.Fatalf("unexpected folio list: %s", list.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM payment_operations`); n != 1 {
		t.Fatalf("no cross-tenant payment should be created")
	}
}

// publicOperation calls the public checkout status endpoint on an engine that mounts only
// billing.PublicRoutes (server wiring is owned by the server package).
func publicOperation(t *testing.T, e *testutil.Env, opID string) (int, string) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	(&billing.Module{Deps: e.Deps, Payments: e.Payments}).PublicRoutes(r.Group("/api/v1"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/public/payment-operations/"+opID, nil))
	return w.Code, w.Body.String()
}
