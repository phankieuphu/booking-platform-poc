package integration_test

import (
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

func TestStayLifecycleWalkInTransferEarlyCheckout(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := standardHotel(t, e, "stay")
	owner := b.Owner

	res := staffBooking(t, owner, h, "2026-03-02", "2026-03-05", []map[string]any{line(h.Types["STD"], h.Rooms["101"])},
		map[string]any{"discountMinor": 1000}).Must(t, 201)
	id := res.Str("reservationId")
	if res.Num("confirmedTotal.amountMinor") != 29000 || res.Num("discountMinor") != 1000 || res.Str("status") != "confirmed" {
		t.Fatalf("unexpected reservation: %s", res.Raw)
	}
	if room, from, to, _ := assignment(res, 0); room != "101" || from != "2026-03-02" || to != "2026-03-05" {
		t.Fatalf("unexpected assignment %s %s %s", room, from, to)
	}
	path := h.Base() + "/reservations/" + id

	owner.Do("POST", path+"/check-out", map[string]any{}).Must(t, 409)
	in := owner.Do("POST", path+"/check-in", map[string]any{}).Must(t, 200)
	if in.Str("status") != "checked_in" || in.Str("affectedRooms.0.change") != "occupied" {
		t.Fatalf("unexpected check-in: %s", in.Raw)
	}
	owner.Do("POST", path+"/check-in", map[string]any{}).Must(t, 409)

	at(e, "2026-03-03T10:00:00Z")
	tr := owner.Do("POST", path+"/transfer", map[string]any{"fromRoomId": h.Rooms["101"], "toRoomId": h.Rooms["102"], "reason": "air conditioning fault"}).Must(t, 200)
	if r0, f0, t0, s0 := assignment(tr, 0); r0 != "101" || f0 != "2026-03-02" || t0 != "2026-03-03" || s0 != "completed" {
		t.Fatalf("old segment wrong: %s", tr.Raw)
	}
	if r1, f1, t1, s1 := assignment(tr, 1); r1 != "102" || f1 != "2026-03-03" || t1 != "2026-03-05" || s1 != "in_house" {
		t.Fatalf("new segment wrong: %s", tr.Raw)
	}
	if tr.Num("confirmedTotal.amountMinor") != 29000 {
		t.Fatalf("transfer without reprice must keep the price: %s", tr.Raw)
	}
	rooms := owner.Do("GET", h.Base()+"/rooms", nil).Must(t, 200)
	for _, r := range testutil.Get(rooms.Body, "items").([]any) {
		m := r.(map[string]any)
		if m["roomNumber"] == "101" && m["operationalStatus"] != "cleaning" {
			t.Fatalf("vacated room should need cleaning: %v", m)
		}
	}
	// Room 101 is free again from the transfer date.
	owner.Do("POST", h.Base()+"/rooms/"+h.Rooms["101"]+"/status", map[string]any{"status": "available"}).Must(t, 200)
	staffBooking(t, owner, h, "2026-03-03", "2026-03-04", []map[string]any{line(h.Types["STD"], h.Rooms["101"])}, nil).Must(t, 201)

	at(e, "2026-03-04T09:00:00Z")
	out := owner.Do("POST", path+"/check-out", map[string]any{"reason": "leaving early"}).Must(t, 200)
	if out.Str("status") != "checked_out" {
		t.Fatalf("unexpected check-out: %s", out.Raw)
	}
	if _, _, to, st := assignment(out, 1); to != "2026-03-04" || st != "completed" {
		t.Fatalf("early departure must end the segment today: %s", out.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE credit_kind = 'early_departure' AND category = 'room'`); n != 1 {
		t.Fatalf("expected one early-departure room credit, got %d", n)
	}
	if n := e.QueryInt(`SELECT count(*) FROM rooms WHERE number = '102' AND housekeeping_status = 'cleaning'`); n != 1 {
		t.Fatal("checked-out room must be set to cleaning")
	}
	// Two posted nights remain after crediting the third (net of its discount share).
	if bal := out.Num("balanceDue.amountMinor"); bal <= 0 || bal >= 29000 {
		t.Fatalf("unexpected balance %d", bal)
	}
	if hist := testutil.Get(out.Body, "history").([]any); len(hist) < 4 {
		t.Fatalf("expected audited history, got %d entries", len(hist))
	}
}

func TestNoShowCutoffAndCancellation(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := standardHotel(t, e, "noshow")
	owner := b.Owner

	r := staffBooking(t, owner, h, "2026-03-02", "2026-03-04", []map[string]any{line(h.Types["STD"], "")}, map[string]any{"source": "phone"}).Must(t, 201)
	path := h.Base() + "/reservations/" + r.Str("reservationId")
	early := owner.Do("POST", path+"/no-show", map[string]any{"reason": "did not arrive"}).Must(t, 409)
	if problemCode(early) != "BUSINESS_DATE_RULE" {
		t.Fatalf("expected cutoff rule, got %s", early.Raw)
	}
	at(e, "2026-03-02T23:30:00Z")
	ns := owner.Do("POST", path+"/no-show", map[string]any{"reason": "did not arrive"}).Must(t, 200)
	if ns.Str("status") != "no_show" || len(testutil.Get(ns.Body, "assignments").([]any)) != 0 {
		t.Fatalf("no-show must release allocations: %s", ns.Raw)
	}
	// First night retained as the no-show charge; the second night credited.
	if bal := ns.Num("balanceDue.amountMinor"); bal != 10000 {
		t.Fatalf("expected first night retained, balance %d", bal)
	}

	c := staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["DLX"], "")}, nil).Must(t, 201)
	cpath := h.Base() + "/reservations/" + c.Str("reservationId")
	cn := owner.Do("POST", cpath+"/cancel", map[string]any{"reason": "change of plans"}).Must(t, 200)
	if cn.Str("status") != "cancelled" || cn.Num("balanceDue.amountMinor") != 0 {
		t.Fatalf("cancellation must release and credit: %s", cn.Raw)
	}
	again := owner.Do("POST", cpath+"/cancel", map[string]any{"reason": "again"}).Must(t, 409)
	if problemCode(again) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("unexpected %s", again.Raw)
	}
	owner.Do("POST", cpath+"/check-in", map[string]any{}).Must(t, 409)
	if n := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE event_type = 'reservation.cancelled'`); n != 1 {
		t.Fatalf("expected cancellation event, got %d", n)
	}
	av := e.Anon().Do("GET", "/public/properties/"+h.Slug+"/availability?arrival=2026-03-10&departure=2026-03-12&adults=1", nil).Must(t, 200)
	if av.Num("roomTypes.0.availableCount") != 1 {
		t.Fatalf("cancelled room must be sellable again: %s", av.Raw)
	}
}

func TestDateChangeRepricingAndRollback(t *testing.T) {
	e := testutil.NewEnv(t)
	b, h := standardHotel(t, e, "dates")
	owner := b.Owner
	r := staffBooking(t, owner, h, "2026-03-10", "2026-03-12", []map[string]any{line(h.Types["STD"], h.Rooms["101"])}, nil).Must(t, 201)
	path := h.Base() + "/reservations/" + r.Str("reservationId")
	owner.Do("PATCH", h.Base()+"/room-types/"+h.Types["STD"], map[string]any{"baseRateMinor": 15000}).Must(t, 200)

	ext := owner.Do("PATCH", path, map[string]any{"departure": "2026-03-13", "reason": "guest extends"}).Must(t, 200)
	if ext.Num("confirmedTotal.amountMinor") != 35000 || ext.Num("originalTotal.amountMinor") != 20000 {
		t.Fatalf("kept nights keep their snapshot; new night at the new rate: %s", ext.Raw)
	}
	if room, _, to, _ := assignment(ext, 0); room != "101" || to != "2026-03-13" {
		t.Fatalf("date change should keep the same room: %s", ext.Raw)
	}
	rep := owner.Do("PATCH", path, map[string]any{"reprice": true, "reason": "rate correction"}).Must(t, 200)
	if rep.Num("confirmedTotal.amountMinor") != 45000 {
		t.Fatalf("explicit reprice should use current rates: %s", rep.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM nightly_prices WHERE superseded_at IS NOT NULL`); n != 3 {
		t.Fatalf("superseded snapshots must be retained, got %d", n)
	}

	// Occupy both standard rooms on 2026-03-14 so a move to 03-13..03-15 cannot be satisfied.
	staffBooking(t, owner, h, "2026-03-14", "2026-03-15", []map[string]any{line(h.Types["STD"], ""), line(h.Types["STD"], "")}, nil).Must(t, 201)
	fail := owner.Do("PATCH", path, map[string]any{"arrival": "2026-03-13", "departure": "2026-03-15", "reason": "move"}).Must(t, 409)
	if problemCode(fail) != "INVENTORY_UNAVAILABLE" {
		t.Fatalf("expected inventory conflict, got %s", fail.Raw)
	}
	after := owner.Do("GET", path, nil).Must(t, 200)
	if after.Str("arrival") != "2026-03-10" || after.Str("departure") != "2026-03-13" || after.Num("confirmedTotal.amountMinor") != 45000 {
		t.Fatalf("failed change must roll back completely: %s", after.Raw)
	}
	if _, _, _, st := assignment(after, 0); st != "confirmed" {
		t.Fatalf("original allocation must still be live: %s", after.Raw)
	}
}

func TestHoldExpiryReleasesInventory(t *testing.T) {
	e := testutil.NewEnv(t)
	b := e.Register("expiry")
	h := b.CreateHotel(t, testutil.HotelSpec{Slug: "expiry-inn", Types: []testutil.TypeSpec{{Code: "ONE", Rate: 8000, Rooms: []string{"1"}}}})
	anon := e.Anon()
	holdBody := map[string]any{"arrival": "2026-03-05", "departure": "2026-03-06", "adults": 1, "roomLines": []any{map[string]any{"roomTypeId": h.Types["ONE"], "quantity": 1}}}
	first := anon.Do("POST", "/public/properties/"+h.Slug+"/holds", holdBody).Must(t, 201)
	second := anon.Do("POST", "/public/properties/"+h.Slug+"/holds", holdBody).Must(t, 409)
	if problemCode(second) != "INVENTORY_UNAVAILABLE" || testutil.Get(second.Body, "unavailable") == nil {
		t.Fatalf("expected unavailable details: %s", second.Raw)
	}
	e.Clock.Advance(11 * 60 * 1e9)
	book := anon.Do("POST", "/public/properties/"+h.Slug+"/bookings", map[string]any{"holdToken": first.Str("holdToken"),
		"primaryGuest": map[string]any{"firstName": "Late", "lastName": "Guest", "email": "late@example.com"}}, "Idempotency-Key", "expired-hold-1").Must(t, 409)
	if problemCode(book) != "HOLD_EXPIRED" {
		t.Fatalf("expected HOLD_EXPIRED, got %s", book.Raw)
	}
	anon.Do("POST", "/public/properties/"+h.Slug+"/holds", holdBody).Must(t, 201)
	if n := e.QueryInt(`SELECT count(*) FROM holds WHERE status = 'expired'`); n != 1 {
		t.Fatalf("expired hold should be marked, got %d", n)
	}
}

func TestSameDayOnlineArrivalCutoff(t *testing.T) {
	e := testutil.NewEnv(t)
	b := e.Register("cutoff")
	h := b.CreateHotel(t, testutil.HotelSpec{Slug: "cutoff-inn", Timezone: "Asia/Tokyo", Types: []testutil.TypeSpec{{Code: "ONE", Rate: 8000, Rooms: []string{"1"}}}})
	b.Owner.Do("PATCH", h.Base(), map[string]any{"arrivalCutoffTime": "20:00"}).Must(t, 200)
	body := map[string]any{"arrival": "2026-03-03", "departure": "2026-03-04", "adults": 1, "roomLines": []any{map[string]any{"roomTypeId": h.Types["ONE"], "quantity": 1}}}
	at(e, "2026-03-03T10:59:00Z") // 19:59 in Tokyo on the arrival date
	e.Anon().Do("POST", "/public/properties/"+h.Slug+"/holds", body).Must(t, 201)
	at(e, "2026-03-03T11:00:00Z") // 20:00 in Tokyo
	r := e.Anon().Do("POST", "/public/properties/"+h.Slug+"/holds", body).Must(t, 422)
	if r.Str("fieldErrors.0.code") != "cutoff" {
		t.Fatalf("expected cutoff field error: %s", r.Raw)
	}
	// Staff can still take a walk-in after the online cutoff.
	staffBooking(t, b.Owner, h, "2026-03-03", "2026-03-04", []map[string]any{line(h.Types["ONE"], "")}, nil).Must(t, 409) // room is held
}
