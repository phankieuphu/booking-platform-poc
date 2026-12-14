package integration_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// policyHotel is a New York property with 10% exclusive tax (the worked-example property).
func policyHotel(t *testing.T, e *testutil.Env, slug string) (*testutil.Business, *testutil.Hotel) {
	t.Helper()
	b := e.Register(slug)
	h := b.CreateHotel(t, testutil.HotelSpec{Slug: slug + "-main", Timezone: "America/New_York", TaxBps: 1000, Types: []testutil.TypeSpec{
		{Code: "STD", Rate: 10000, Adults: 2, Rooms: []string{"101", "102", "103", "104"}},
		{Code: "DLX", Rate: 18000, Adults: 2, Rooms: []string{"201"}},
	}})
	return b, h
}

func fee(kind string, extra ...any) map[string]any {
	f := map[string]any{"kind": kind}
	for i := 0; i+1 < len(extra); i += 2 {
		f[extra[i].(string)] = extra[i+1]
	}
	return f
}

// proposedRules is the illustrative (not approved) rule set from the decision record.
func proposedRules() map[string]any {
	return map[string]any{
		"tax": map[string]any{"mode": "exclusive", "rateBps": 1000, "rounding": "per_night_half_away_from_zero"},
		"cancellation": map[string]any{"cutoff": map[string]any{"daysBeforeArrival": 1, "localTime": "18:00"},
			"feeBeforeCutoff": fee("none"), "feeAfterCutoff": fee("first_night")},
		"noShow":  map[string]any{"earliestLocalTime": "23:00", "fee": fee("first_night")},
		"invoice": map[string]any{"prefix": "HBR-", "minDigits": 5},
	}
}

// publishRules drafts, edits, and publishes rules (effective now unless extra sets the date) and
// returns the published version.
func publishRules(t *testing.T, c *testutil.Client, h *testutil.Hotel, rules map[string]any, extra map[string]any) testutil.Resp {
	t.Helper()
	d := c.Do("POST", h.Base()+"/policies/drafts", map[string]any{"rules": rules}).Must(t, 201)
	body := map[string]any{"revision": d.Num("revision"), "reason": "operator-approved rules"}
	for k, v := range extra {
		body[k] = v
	}
	return c.Do("POST", h.Base()+"/policies/drafts/"+d.Str("policyVersionId")+"/publish", body).Must(t, 200)
}

func activate(t *testing.T, c *testutil.Client, h *testutil.Hotel, on bool) testutil.Resp {
	t.Helper()
	return c.Do("PUT", h.Base()+"/policies/activation", map[string]any{"enabled": on, "reason": "release switch"}).Must(t, 200)
}

func hold(t *testing.T, e *testutil.Env, h *testutil.Hotel, arrival, departure string, rooms int) testutil.Resp {
	t.Helper()
	return e.Anon().Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": arrival, "departure": departure,
		"adults": rooms, "roomLines": []any{map[string]any{"roomTypeId": h.Types["STD"], "quantity": rooms}}}).Must(t, 201)
}

func book(t *testing.T, e *testutil.Env, h *testutil.Hotel, token, key string, payment map[string]any) testutil.Resp {
	t.Helper()
	body := map[string]any{"holdToken": token, "primaryGuest": map[string]any{"firstName": "Ada", "lastName": "Lovelace", "email": "ada@example.com"}}
	if payment != nil {
		body["payment"] = payment
	}
	return e.Anon().Do("POST", "/public/properties/"+h.Slug+"/bookings", body, "Idempotency-Key", key).Must(t, 201)
}

func fieldCode(r testutil.Resp) string { return r.Str("fieldErrors.0.code") }

func TestPolicyDraftPublishAndAuthorization(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "harbor")
	owner := b.Owner
	manager, _ := addStaff(t, e, owner, "manager@harbor.test", "Manager", h.ID)
	reception, _ := addStaff(t, e, owner, "desk@harbor.test", "Receptionist", h.ID)
	unassigned, _ := addStaff(t, e, owner, "other@harbor.test", "Manager")
	stranger := e.Register("rival").Owner

	ov := owner.Do("GET", h.Base()+"/policies", nil).Must(t, 200)
	if testutil.Get(ov.Body, "activation.enabled") != false || testutil.Get(ov.Body, "appliesToNewBookings.isLegacy") != true ||
		ov.Num("current.rules.tax.rateBps") != 1000 || ov.Str("current.rules.invoice.prefix") != "INV-" || ov.Str("current.state") != "current" ||
		testutil.Get(ov.Body, "draft") != nil {
		t.Fatalf("unexpected legacy overview: %s", ov.Raw)
	}
	legacyID := ov.Str("legacyVersionId")

	// Scope and permission checks reuse property assignment: 404 outside scope, 403 inside.
	unassigned.Do("GET", h.Base()+"/policies", nil).Must(t, 404)
	stranger.Do("GET", h.Base()+"/policies", nil).Must(t, 404)
	stranger.Do("GET", h.Base()+"/policies/versions/"+legacyID, nil).Must(t, 404)
	reception.Do("GET", h.Base()+"/policies", nil).Must(t, 200)
	reception.Do("POST", h.Base()+"/policies/drafts", map[string]any{}).Must(t, 403)

	d := manager.Do("POST", h.Base()+"/policies/drafts", map[string]any{}).Must(t, 201)
	draftID := d.Str("policyVersionId")
	if d.Str("status") != "draft" || d.Num("revision") != 1 || d.Num("rules.tax.rateBps") != 1000 || d.Str("basedOnVersionId") != legacyID {
		t.Fatalf("draft must copy the current rules: %s", d.Raw)
	}
	if r := manager.Do("POST", h.Base()+"/policies/drafts", map[string]any{}).Must(t, 409); problemCode(r) != "POLICY_DRAFT_EXISTS" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	bad := proposedRules()
	bad["invoice"] = map[string]any{"prefix": "bad prefix", "minDigits": 0}
	if r := manager.Do("PATCH", h.Base()+"/policies/drafts/"+draftID, map[string]any{"revision": 1, "rules": bad}).Must(t, 422); r.Str("fieldErrors.0.field") != "rules.invoice.prefix" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	unknown := proposedRules()
	unknown["tax"].(map[string]any)["exempt"] = true
	manager.Do("PATCH", h.Base()+"/policies/drafts/"+draftID, map[string]any{"revision": 1, "rules": unknown}).Must(t, 422)

	up := manager.Do("PATCH", h.Base()+"/policies/drafts/"+draftID, map[string]any{"revision": 1, "rules": proposedRules()}).Must(t, 200)
	if up.Num("revision") != 2 {
		t.Fatalf("revision must increment: %s", up.Raw)
	}
	stale := owner.Do("PATCH", h.Base()+"/policies/drafts/"+draftID, map[string]any{"revision": 1, "rules": proposedRules()}).Must(t, 409)
	if problemCode(stale) != "STALE_REVISION" || stale.Num("currentRevision") != 2 {
		t.Fatalf("stale edit must be rejected with the current revision: %s", stale.Raw)
	}

	pv := manager.Do("POST", h.Base()+"/policies/drafts/"+draftID+"/preview", map[string]any{"arrival": "2026-03-15", "departure": "2026-03-18",
		"rooms": 2, "roomTypeId": h.Types["STD"]}).Must(t, 200)
	// Worked example: 2 rooms x 3 nights at 10,000 + 10% tax.
	if pv.Num("draft.grandTotal.amountMinor") != 66000 || pv.Num("draft.cancellationFeeAfterCutoff.amountMinor") != 22000 ||
		pv.Num("draft.cancellationFeeBeforeCutoff.amountMinor") != 0 || pv.Str("draft.freeCancellationUntil") != "2026-03-14T22:00:00Z" ||
		pv.Str("draft.nextInvoiceNumber") != "HBR-00001" || testutil.Get(pv.Body, "compareTo.isLegacy") != true ||
		pv.Num("compareTo.cancellationFeeAfterCutoff.amountMinor") != 0 || pv.Num("compareTo.noShowFee.amountMinor") != 22000 {
		t.Fatalf("unexpected preview: %s", pv.Raw)
	}

	pub := map[string]any{"revision": 2, "reason": "Approved by finance", "effectiveDate": "2026-03-05", "signOffReference": "SIGNOFF-7"}
	if r := manager.Do("POST", h.Base()+"/policies/drafts/"+draftID+"/publish", pub).Must(t, 403); r.Str("detail") != "missing permission policies.publish" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	past := owner.Do("POST", h.Base()+"/policies/drafts/"+draftID+"/publish", map[string]any{"revision": 2, "reason": "x", "effectiveDate": "2026-03-01"}).Must(t, 422)
	if fieldCode(past) != "past" {
		t.Fatalf("unexpected %s", past.Raw)
	}
	if r := owner.Do("POST", h.Base()+"/policies/drafts/"+draftID+"/publish", map[string]any{"revision": 1, "reason": "x"}).Must(t, 409); problemCode(r) != "STALE_REVISION" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	v2 := owner.Do("POST", h.Base()+"/policies/drafts/"+draftID+"/publish", pub).Must(t, 200)
	// 2026-03-05 00:00 EST = 05:00 UTC.
	if v2.Num("versionNo") != 2 || v2.Str("state") != "scheduled" || v2.Str("effectiveFrom") != "2026-03-05T05:00:00Z" ||
		v2.Str("effectiveDate") != "2026-03-05" || v2.Str("publishedBy") != b.Email || v2.Str("signOffReference") != "SIGNOFF-7" {
		t.Fatalf("unexpected publication: %s", v2.Raw)
	}
	if r := owner.Do("PATCH", h.Base()+"/policies/drafts/"+draftID, map[string]any{"revision": 2, "rules": proposedRules()}).Must(t, 409); problemCode(r) != "POLICY_NOT_DRAFT" {
		t.Fatalf("published versions are immutable: %s", r.Raw)
	}

	// A conflicting (earlier) effective date is rejected; the draft can then be discarded.
	d2 := owner.Do("POST", h.Base()+"/policies/drafts", map[string]any{}).Must(t, 201)
	if r := owner.Do("POST", h.Base()+"/policies/drafts/"+d2.Str("policyVersionId")+"/publish",
		map[string]any{"revision": 1, "reason": "x", "effectiveDate": "2026-03-04"}).Must(t, 409); problemCode(r) != "POLICY_EFFECTIVE_CONFLICT" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	owner.Do("DELETE", h.Base()+"/policies/drafts/"+d2.Str("policyVersionId")+"?revision=9", nil).Must(t, 409)
	owner.Do("DELETE", h.Base()+"/policies/drafts/"+d2.Str("policyVersionId")+"?revision=1", nil).Must(t, 204)

	ov = owner.Do("GET", h.Base()+"/policies", nil).Must(t, 200)
	if len(testutil.Get(ov.Body, "scheduled").([]any)) != 1 || ov.Str("scheduled.0.policyVersionId") != v2.Str("policyVersionId") {
		t.Fatalf("v2 must be scheduled: %s", ov.Raw)
	}
	page := owner.Do("GET", h.Base()+"/policies/history?limit=1", nil).Must(t, 200)
	if page.Str("nextCursor") == "" || len(testutil.Get(page.Body, "items").([]any)) != 1 {
		t.Fatalf("history must paginate: %s", page.Raw)
	}
	page2 := owner.Do("GET", h.Base()+"/policies/history?limit=10&cursor="+page.Str("nextCursor"), nil).Must(t, 200)
	if len(testutil.Get(page2.Body, "items").([]any)) != 1 {
		t.Fatalf("expected the remaining event: %s", page2.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM audit_events WHERE action LIKE 'policy.%'`); n != 5 {
		t.Fatalf("expected 5 audited policy actions (2 drafts created, 1 update, 1 publish, 1 discard), got %d", n)
	}

	// The runtime role cannot modify a published version, even inside its own tenant.
	err := e.DB.InTenant(context.Background(), db.Scope{TenantID: uuid.MustParse(b.TenantID)}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE policy_versions SET rules = '{}' WHERE id = $1`, v2.Str("policyVersionId"))
		return err
	})
	if code, constraint := db.PgCode(err); code != "23514" || constraint != "policy_versions_immutable" {
		t.Fatalf("expected immutability violation, got %v", err)
	}
}

func TestPolicyPinningActivationAndCancellationAfterCutoff(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "pin")
	owner := b.Owner
	reception, _ := addStaff(t, e, owner, "desk@pin.test", "Receptionist", h.ID)
	v2 := publishRules(t, owner, h, proposedRules(), nil)

	// Published but not activated: new quotes still use the legacy baseline.
	early := hold(t, e, h, "2026-03-10", "2026-03-12", 1)
	if testutil.Get(early.Body, "policy.legacy") != true || testutil.Get(early.Body, "policy.freeCancellationUntil") != nil {
		t.Fatalf("inactive policies must not apply: %s", early.Raw)
	}
	activate(t, owner, h, true)
	h2 := hold(t, e, h, "2026-03-10", "2026-03-12", 2)
	// Arrival 2026-03-10 is after the DST change: 18:00 EDT on 03-09 is 22:00 UTC.
	if h2.Num("policy.versionNo") != 2 || h2.Str("policy.freeCancellationUntil") != "2026-03-09T22:00:00Z" ||
		h2.Num("taxBreakdown.0.rateBps") != 1000 || h2.Num("taxBreakdown.0.tax.amountMinor") != 4000 || h2.Num("grandTotal.amountMinor") != 44000 {
		t.Fatalf("hold must pin v2 and show terms and tax: %s", h2.Raw)
	}
	// A hold created before activation keeps its terms when booked after the change.
	racing := book(t, e, h, early.Str("holdToken"), "pin-racing-001", nil)
	if testutil.Get(racing.Body, "agreedTerms.legacy") != true {
		t.Fatalf("booking must inherit the hold's pinned version: %s", racing.Raw)
	}
	bk := book(t, e, h, h2.Str("holdToken"), "pin-booking-01", map[string]any{"method": "simulated_card", "amount": "deposit"})
	if bk.Str("policyVersionId") != v2.Str("policyVersionId") || bk.Num("agreedTerms.versionNo") != 2 || bk.Num("paymentAmount.amountMinor") != 13200 {
		t.Fatalf("unexpected booking: %s", bk.Raw)
	}
	lk := e.Anon().Do("POST", "/public/reservation-lookup", map[string]any{"bookingReference": bk.Str("bookingReference"), "email": "ada@example.com"}).Must(t, 200)
	if lk.Num("agreedTerms.versionNo") != 2 || lk.Str("agreedTerms.cancellation.feeAfterCutoff.kind") != "first_night" || lk.Num("taxTotal.amountMinor") != 4000 {
		t.Fatalf("lookup must summarise the agreed terms: %s", lk.Raw)
	}

	// Switching activation off affects new transactions only.
	activate(t, owner, h, false)
	if r := hold(t, e, h, "2026-03-20", "2026-03-21", 1); testutil.Get(r.Body, "policy.legacy") != true {
		t.Fatalf("deactivated property must quote legacy terms: %s", r.Raw)
	}
	path := h.Base() + "/reservations/" + bk.Str("reservationId")
	res := owner.Do("GET", path, nil).Must(t, 200)
	if res.Num("agreedTerms.versionNo") != 2 || res.Str("policyVersionId") != v2.Str("policyVersionId") {
		t.Fatalf("existing booking must keep its agreed terms: %s", res.Raw)
	}

	// C-1: before the cutoff there is no fee.
	a := reception.Do("GET", path+"/policy-assessment?action=cancel", nil).Must(t, 200)
	if testutil.Get(a.Body, "beforeCutoff") != true || a.Num("fee.amount.amountMinor") != 0 || testutil.Get(a.Body, "override.permitted") != false ||
		len(testutil.Get(a.Body, "roomsReleased").([]any)) != 2 {
		t.Fatalf("unexpected assessment: %s", a.Raw)
	}
	// C-2: at the cutoff instant the first night of both rooms is retained.
	at(e, "2026-03-09T22:00:00Z")
	a = owner.Do("GET", path+"/policy-assessment?action=cancel", nil).Must(t, 200)
	if testutil.Get(a.Body, "beforeCutoff") != false || a.Num("fee.amount.amountMinor") != 22000 || a.Str("fee.method") != "retained_nights" ||
		a.Num("estimatedBalanceAfter.amountMinor") != 22000-13200 || testutil.Get(a.Body, "override.cutoffOverridable") != true {
		t.Fatalf("unexpected late assessment: %s", a.Raw)
	}
	waive := map[string]any{"reason": "late", "override": map[string]any{"feeAmountMinor": 0, "reason": "goodwill"}}
	if r := reception.Do("POST", path+"/cancel", waive).Must(t, 403); r.Str("detail") != "missing permission reservations.policy_override" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	changed := reception.Do("POST", path+"/cancel", map[string]any{"reason": "late", "expectedFeeMinor": 0}).Must(t, 409)
	if problemCode(changed) != "POLICY_FEE_CHANGED" || changed.Num("currentFeeMinor") != 22000 {
		t.Fatalf("unexpected %s", changed.Raw)
	}
	partial := owner.Do("POST", path+"/cancel", map[string]any{"reason": "late", "override": map[string]any{"feeAmountMinor": 5000, "reason": "x"}}).Must(t, 422)
	if fieldCode(partial) != "retained_night_partial" {
		t.Fatalf("unexpected %s", partial.Raw)
	}
	cn := reception.Do("POST", path+"/cancel", map[string]any{"reason": "late cancellation", "expectedFeeMinor": 22000}).Must(t, 200)
	if cn.Str("status") != "cancelled" || cn.Num("balanceDue.amountMinor") != 22000-13200 || len(testutil.Get(cn.Body, "assignments").([]any)) != 0 {
		t.Fatalf("unexpected cancellation: %s", cn.Raw)
	}
	// Retries cannot assess twice.
	if r := owner.Do("POST", path+"/cancel", map[string]any{"reason": "again"}).Must(t, 409); problemCode(r) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM reservation_fee_assessments WHERE reservation_id = $1 AND applied_minor = 22000
		AND policy_version_id = $2`, bk.Str("reservationId"), v2.Str("policyVersionId")); n != 1 {
		t.Fatalf("expected one assessment, got %d", n)
	}
	// The legacy-pinned booking cancels after the same cutoff with no fee.
	rp := h.Base() + "/reservations/" + racing.Str("reservationId")
	if r := owner.Do("POST", rp+"/cancel", map[string]any{"reason": "change"}).Must(t, 200); r.Num("balanceDue.amountMinor") != 0 {
		t.Fatalf("legacy cancellation must credit everything: %s", r.Raw)
	}
}

func TestPolicyChargeFeesOverridesAndNoShowCutoff(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "fees")
	owner := b.Owner
	manager, _ := addStaff(t, e, owner, "manager@fees.test", "Manager", h.ID)
	reception, _ := addStaff(t, e, owner, "desk@fees.test", "Receptionist", h.ID)
	rules := proposedRules()
	rules["cancellation"] = map[string]any{"cutoff": nil, "feeBeforeCutoff": fee("percent_of_room_total", "bps", 2500), "feeAfterCutoff": fee("none")}
	rules["noShow"] = map[string]any{"earliestLocalTime": "20:00", "fee": fee("fixed", "amountMinor", 5000)}
	publishRules(t, owner, h, rules, nil)
	activate(t, owner, h, true)

	r1 := staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	p1 := h.Base() + "/reservations/" + r1.Str("reservationId")
	// 25% of 20,000 room net = 5,000, posted once as a fee charge.
	c1 := owner.Do("POST", p1+"/cancel", map[string]any{"reason": "change"}).Must(t, 200)
	if c1.Num("balanceDue.amountMinor") != 5000 {
		t.Fatalf("fee must remain due: %s", c1.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries e JOIN folios f ON f.id = e.folio_id
		WHERE f.reservation_id = $1 AND e.category = 'fee' AND e.amount_minor = 5000`, r1.Str("reservationId")); n != 1 {
		t.Fatalf("expected one fee charge, got %d", n)
	}

	r2 := staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	p2 := h.Base() + "/reservations/" + r2.Str("reservationId")
	over := manager.Do("POST", p2+"/cancel", map[string]any{"reason": "x", "override": map[string]any{"feeAmountMinor": 6000, "reason": "x"}}).Must(t, 422)
	if fieldCode(over) != "exceeds_policy" {
		t.Fatalf("unexpected %s", over.Raw)
	}
	w := manager.Do("POST", p2+"/cancel", map[string]any{"reason": "hospital", "override": map[string]any{"feeAmountMinor": 0, "reason": "medical certificate"}}).Must(t, 200)
	if w.Num("balanceDue.amountMinor") != 0 {
		t.Fatalf("waived fee must not post: %s", w.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM reservation_fee_assessments WHERE reservation_id = $1 AND fee_overridden AND applied_minor = 0
		AND computed_minor = 5000 AND override_reason = 'medical certificate' AND fee_entry_id IS NULL`, r2.Str("reservationId")); n != 1 {
		t.Fatalf("override must be recorded with its reason")
	}

	// No-show: arrival today (10:00 EST); earliest 20:00 local.
	r3 := staffBooking(t, owner, h, "2026-03-02", "2026-03-04", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	p3 := h.Base() + "/reservations/" + r3.Str("reservationId")
	a := manager.Do("GET", p3+"/policy-assessment?action=no_show", nil).Must(t, 200)
	if testutil.Get(a.Body, "allowed") != false || a.Str("blockedBy.code") != "BUSINESS_DATE_RULE" || a.Str("cutoffAt") != "2026-03-03T01:00:00Z" ||
		testutil.Get(a.Body, "override.cutoffOverridable") != true {
		t.Fatalf("unexpected no-show assessment: %s", a.Raw)
	}
	if r := reception.Do("POST", p3+"/no-show", map[string]any{"reason": "x"}).Must(t, 409); problemCode(r) != "BUSINESS_DATE_RULE" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	reception.Do("POST", p3+"/no-show", map[string]any{"reason": "x", "override": map[string]any{"ignoreCutoff": true, "reason": "guest called"}}).Must(t, 403)
	ns := manager.Do("POST", p3+"/no-show", map[string]any{"reason": "no arrival", "override": map[string]any{"ignoreCutoff": true, "reason": "guest called to cancel arrival"}}).Must(t, 200)
	if ns.Str("status") != "no_show" || ns.Num("balanceDue.amountMinor") != 5000 {
		t.Fatalf("fixed no-show fee: %s", ns.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM reservation_fee_assessments WHERE reservation_id = $1 AND kind = 'no_show' AND cutoff_overridden`, r3.Str("reservationId")); n != 1 {
		t.Fatal("cutoff override must be recorded")
	}
	// A future arrival cannot be marked no-show even with an override.
	r4 := staffBooking(t, owner, h, "2026-03-10", "2026-03-11", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	manager.Do("POST", h.Base()+"/reservations/"+r4.Str("reservationId")+"/no-show",
		map[string]any{"reason": "x", "override": map[string]any{"ignoreCutoff": true, "reason": "x"}}).Must(t, 409)
}

func TestPolicyInvoiceNumberingTaxBreakdownAndConcurrentIssuance(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "inv")
	owner := b.Owner
	folio := func(arrival, departure string) string {
		r := staffBooking(t, owner, h, arrival, departure, []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
		return r.Str("folioId")
	}
	issue := func(folioID string) testutil.Resp {
		return owner.Do("POST", h.Base()+"/folios/"+folioID+"/invoices", map[string]any{})
	}
	i1 := issue(folio("2026-03-10", "2026-03-12")).Must(t, 201)
	if i1.Str("invoiceNumber") != "INV-000001" || i1.Str("numbering.prefix") != "INV-" || i1.Num("numbering.sequence") != 1 ||
		i1.Str("taxBreakdown.0.mode") != "exclusive" || i1.Num("taxBreakdown.0.rateBps") != 1000 ||
		i1.Num("taxBreakdown.0.taxable.amountMinor") != 20000 || i1.Num("taxBreakdown.0.tax.amountMinor") != 2000 {
		t.Fatalf("unexpected legacy invoice: %s", i1.Raw)
	}
	rules := proposedRules()
	rules["tax"] = map[string]any{"mode": "inclusive", "rateBps": 1000, "rounding": "per_night_half_away_from_zero"}
	publishRules(t, owner, h, rules, nil)
	activate(t, owner, h, true)

	r := staffBooking(t, owner, h, "2026-03-10", "2026-03-11", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	// T-1: inclusive 10,000 contains 909 tax.
	if r.Num("price.grandTotal.amountMinor") != 10000 || r.Num("price.taxTotal.amountMinor") != 909 || r.Str("taxBreakdown.0.mode") != "inclusive" {
		t.Fatalf("unexpected inclusive pricing: %s", r.Raw)
	}
	i2 := issue(r.Str("folioId")).Must(t, 201)
	// I-1: the sequence continues under the new format.
	if i2.Str("invoiceNumber") != "HBR-00002" || i2.Num("taxBreakdown.0.taxable.amountMinor") != 9091 || i2.Num("taxBreakdown.0.tax.amountMinor") != 909 {
		t.Fatalf("unexpected invoice: %s", i2.Raw)
	}
	if got := owner.Do("GET", h.Base()+"/invoices/"+i1.Str("invoiceId"), nil).Must(t, 200); got.Str("invoiceNumber") != "INV-000001" {
		t.Fatalf("issued invoices keep their number: %s", got.Raw)
	}

	// Concurrent issuance allocates unique, gapless numbers.
	var folios []string
	for i := 0; i < 6; i++ {
		folios = append(folios, folio(fmt.Sprintf("2026-04-%02d", 1+i*2), fmt.Sprintf("2026-04-%02d", 2+i*2)))
	}
	var wg sync.WaitGroup
	statuses := make([]int, len(folios))
	for i, f := range folios {
		wg.Add(1)
		go func(i int, f string) {
			defer wg.Done()
			statuses[i] = issue(f).Status
		}(i, f)
	}
	wg.Wait()
	for i, s := range statuses {
		if s != 201 {
			t.Fatalf("issuance %d returned %d", i, s)
		}
	}
	if n := e.QueryInt(`SELECT count(DISTINCT sequence) FROM invoices WHERE property_id = $1 AND sequence BETWEEN 3 AND 8`, h.ID); n != 6 {
		t.Fatalf("expected sequences 3..8, got %d distinct", n)
	}
	if n := e.QueryInt(`SELECT max(sequence) FROM invoices WHERE property_id = $1`, h.ID); n != 8 {
		t.Fatalf("expected gapless sequence, max %d", n)
	}
}

func TestConcurrentPublicationIsSerialised(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "race")
	d := b.Owner.Do("POST", h.Base()+"/policies/drafts", map[string]any{"rules": proposedRules()}).Must(t, 201)
	var wg sync.WaitGroup
	results := make([]testutil.Resp, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = b.Owner.Do("POST", h.Base()+"/policies/drafts/"+d.Str("policyVersionId")+"/publish",
				map[string]any{"revision": 1, "reason": fmt.Sprintf("attempt %d", i)})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, r := range results {
		switch r.Status {
		case 200:
			ok++
		case 409:
		default:
			t.Fatalf("unexpected %d: %s", r.Status, r.Raw)
		}
	}
	if ok != 1 {
		t.Fatalf("exactly one publication must win, got %d", ok)
	}
	if n := e.QueryInt(`SELECT count(*) FROM policy_publications WHERE property_id = $1 AND action = 'published'`, h.ID); n != 2 {
		t.Fatalf("expected legacy + one publication, got %d", n)
	}
}

func TestApplyCurrentPolicyIsExplicitAndRepricesOnlyOnRequest(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := policyHotel(t, e, "repin")
	owner := b.Owner
	r := staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	path := h.Base() + "/reservations/" + r.Str("reservationId")
	rules := proposedRules()
	rules["tax"] = map[string]any{"mode": "exclusive", "rateBps": 2000, "rounding": "per_night_half_away_from_zero"}
	v2 := publishRules(t, owner, h, rules, nil)
	activate(t, owner, h, true)

	// A date change alone keeps the agreed terms and taxes new nights at the pinned (legacy) rate.
	moved := owner.Do("PATCH", path, map[string]any{"departure": "2026-03-13", "reason": "extend"}).Must(t, 200)
	if testutil.Get(moved.Body, "agreedTerms.legacy") != true || moved.Num("price.taxTotal.amountMinor") != 3000 {
		t.Fatalf("terms must not change implicitly: %s", moved.Raw)
	}
	re := owner.Do("PATCH", path, map[string]any{"applyCurrentPolicy": true, "reprice": true, "reason": "guest accepted new terms"}).Must(t, 200)
	if re.Str("policyVersionId") != v2.Str("policyVersionId") || re.Num("agreedTerms.versionNo") != 2 || re.Num("price.taxTotal.amountMinor") != 6000 {
		t.Fatalf("explicit re-pin with reprice: %s", re.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM audit_events WHERE action = 'reservation.terms_changed' AND target_id = $1
		AND metadata->>'policyVersionId' = $2`, r.Str("reservationId"), v2.Str("policyVersionId")); n != 1 {
		t.Fatal("re-pinning must be audited")
	}
}

func TestPolicyTablesEnforceTenantAndPropertyIsolation(t *testing.T) {
	e := testutil.NewEnv(t)
	a, ha := policyHotel(t, e, "iso-a")
	b, _ := policyHotel(t, e, "iso-b")
	hb2 := a.CreateHotel(t, testutil.HotelSpec{Slug: "iso-a-annex", Types: []testutil.TypeSpec{{Code: "STD", Rate: 5000, Rooms: []string{"1"}}}})
	r := staffBooking(t, a.Owner, ha, "2026-03-10", "2026-03-11", []map[string]any{line(ha.Types["STD"], "")}, nil).Must(t, 201)
	ctx := context.Background()
	count := func(tenant string) int {
		var n int
		if err := e.DB.InTenant(ctx, db.Scope{TenantID: uuid.MustParse(tenant)}, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM policy_versions`).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(a.TenantID) != 2 || count(b.TenantID) != 1 {
		t.Fatalf("RLS must scope policy versions: a=%d b=%d", count(a.TenantID), count(b.TenantID))
	}
	var none int
	_ = e.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM policy_versions`).Scan(&none)
	})
	if none != 0 {
		t.Fatal("no tenant context must see nothing")
	}
	// A reservation cannot reference another property's policy version (composite foreign key).
	err := e.DB.InTenant(ctx, db.Scope{TenantID: uuid.MustParse(a.TenantID)}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE reservations SET policy_version_id = (SELECT id FROM policy_versions WHERE property_id = $2 AND is_legacy)
			WHERE id = $1`, r.Str("reservationId"), hb2.ID)
		return err
	})
	if code, _ := db.PgCode(err); code != "23503" {
		t.Fatalf("expected a foreign key violation, got %v", err)
	}
	legacyOther := a.Owner.Do("GET", hb2.Base()+"/policies", nil).Must(t, 200).Str("legacyVersionId")
	a.Owner.Do("GET", ha.Base()+"/policies/versions/"+legacyOther, nil).Must(t, 404)
}
