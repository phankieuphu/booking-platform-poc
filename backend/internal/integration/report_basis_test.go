package integration_test

import (
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// R-1 (docs/policies/operating-policies.md): advance postings, a cancellation, and a no-show make
// legacy ADR diverge from occupied revenue; the stay-night preview reconciles numerator and
// denominator with reservation nights and posted entries.
func TestReportCalculationBasesAndHalfOpenRange(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := standardHotel(t, e, "kpi")
	owner := b.Owner
	a := staffBooking(t, owner, h, "2026-03-02", "2026-03-05", []map[string]any{line(h.Types["STD"], h.Rooms["101"])}, nil).Must(t, 201)
	ns := staffBooking(t, owner, h, "2026-03-02", "2026-03-04", []map[string]any{line(h.Types["STD"], h.Rooms["102"])}, nil).Must(t, 201)
	staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["DLX"], "")}, nil).Must(t, 201)
	c := staffBooking(t, owner, h, "2026-03-12", "2026-03-13", []map[string]any{line(h.Types["STD"], "")}, nil).Must(t, 201)
	owner.Do("POST", h.Base()+"/reservations/"+a.Str("reservationId")+"/check-in", map[string]any{}).Must(t, 200)
	owner.Do("POST", h.Base()+"/reservations/"+c.Str("reservationId")+"/cancel", map[string]any{"reason": "change"}).Must(t, 200)
	at(e, "2026-03-02T23:30:00Z")
	owner.Do("POST", h.Base()+"/reservations/"+ns.Str("reservationId")+"/no-show", map[string]any{"reason": "did not arrive"}).Must(t, 200)
	at(e, "2026-03-04T12:00:00Z")

	base := h.Base() + "/reports/dashboard?from=2026-03-01"
	legacy := owner.Do("GET", base+"&end=2026-03-16", nil).Must(t, 200)
	compat := owner.Do("GET", base+"&to=2026-03-15", nil).Must(t, 200)
	if legacy.Str("to") != "2026-03-15" || legacy.Str("end") != "2026-03-16" || legacy.Str("calculation.version") != "legacy-v1" ||
		legacy.Str("calculation.range.requestedWith") != "end" || compat.Str("calculation.range.requestedWith") != "to" ||
		legacy.Str("calculation.definitions.adr") == "" {
		t.Fatalf("unexpected calculation metadata: %s", legacy.Raw)
	}
	// 30,000 (A) + 20,000 - 10,000 (B no-show credit) + 36,000 (advance DLX) + 10,000 - 10,000 (cancelled) = 76,000.
	if money(legacy, "totals.lodgingRevenue") != 76000 || legacy.Num("totals.occupiedRoomNights") != 3 || money(legacy, "totals.adr") != 25333 ||
		money(compat, "totals.lodgingRevenue") != 76000 || testutil.Get(legacy.Body, "totals.occupiedRoomRevenue") != nil {
		t.Fatalf("legacy totals: %s", legacy.Raw)
	}
	sn := owner.Do("GET", base+"&end=2026-03-16&calculation=stay_night", nil).Must(t, 200)
	if sn.Str("calculation.status") != "preview_pending_signoff" || sn.Str("calculation.dateBasis") != "stay_night" {
		t.Fatalf("stay-night metadata: %s", sn.Raw)
	}
	// Realized nights 03-01..03-03: A occupied 03-02 and 03-03 (20,000); B's retained no-show night (10,000).
	if money(sn, "totals.lodgingRevenue") != 30000 || money(sn, "totals.occupiedRoomRevenue") != 20000 || money(sn, "totals.unoccupiedRoomRevenue") != 10000 ||
		sn.Num("totals.occupiedRoomNights") != 2 || sn.Num("totals.sellableRoomNights") != 9 || money(sn, "totals.adr") != 10000 || money(sn, "totals.revpar") != 3333 {
		t.Fatalf("stay-night totals: %s", sn.Raw)
	}
	// Reconcile: occupied revenue equals the current nightly prices of occupied realized nights.
	if n := e.QueryInt(`SELECT coalesce(sum(np.rate_minor - np.discount_minor), 0) FROM nightly_prices np
		JOIN room_allocations a ON a.reservation_line_id = np.reservation_line_id AND a.status IN ('in_house', 'completed') AND a.stay @> np.night
		WHERE np.superseded_at IS NULL AND np.night < '2026-03-04' AND np.property_id = $1`, h.ID); n != 20000 {
		t.Fatalf("source rows give %d", n)
	}
	if r := owner.Do("GET", base+"&to=2026-03-15&end=2026-03-16", nil).Must(t, 422); r.Str("fieldErrors.0.field") != "end" {
		t.Fatalf("unexpected %s", r.Raw)
	}
	owner.Do("GET", base, nil).Must(t, 422)
	owner.Do("GET", base+"&end=2026-03-16&calculation=forecast", nil).Must(t, 422)
}
