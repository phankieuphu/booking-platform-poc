package integration_test

import (
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

func standardHotel(t *testing.T, e *testutil.Env, slug string) (*testutil.Business, *testutil.Hotel) {
	b := e.Register(slug)
	h := b.CreateHotel(t, testutil.HotelSpec{Slug: slug + "-main", Types: []testutil.TypeSpec{
		{Code: "STD", Rate: 10000, Adults: 2, Rooms: []string{"101", "102"}},
		{Code: "DLX", Rate: 18000, Adults: 2, Children: 2, Rooms: []string{"201"}},
	}})
	return b, h
}

func TestPublicBookingHappyPath(t *testing.T) {
	e := testutil.NewEnv(t)
	_, h := standardHotel(t, e, "acme")
	anon := e.Anon()

	prop := anon.Do("GET", "/public/properties/"+h.Slug, nil).Must(t, 200)
	if n := len(testutil.Get(prop.Body, "roomTypes").([]any)); n != 2 {
		t.Fatalf("expected 2 room types, got %d", n)
	}
	av := anon.Do("GET", "/public/properties/"+h.Slug+"/availability?arrival=2026-03-10&departure=2026-03-12&adults=2", nil).Must(t, 200)
	if av.Num("roomTypes.1.availableCount") != 2 { // ordered by code: DLX, STD
		t.Fatalf("unexpected availability: %s", av.Raw)
	}
	hold := anon.Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": "2026-03-10", "departure": "2026-03-12",
		"adults": 3, "children": 0, "roomLines": []any{map[string]any{"roomTypeId": h.Types["STD"], "quantity": 2}}}).Must(t, 201)
	if hold.Num("grandTotal.amountMinor") != 40000 || hold.Num("lines.0.quantity") != 2 {
		t.Fatalf("unexpected quote: %s", hold.Raw)
	}
	body := map[string]any{"holdToken": hold.Str("holdToken"), "primaryGuest": map[string]any{"firstName": "Ada", "lastName": "Lovelace", "email": "ada@example.com"},
		"payment": map[string]any{"method": "simulated_card", "simulatorToken": "sim_approve"}}
	bk := anon.Do("POST", "/public/properties/"+h.Slug+"/bookings", body, "Idempotency-Key", "booking-key-0001").Must(t, 201)
	if bk.Str("reservationState") != "confirmed" || bk.Str("paymentState") != "paid" || bk.Str("operationId") == "" {
		t.Fatalf("unexpected booking: %s", bk.Raw)
	}
	// Replay returns the same booking without creating another one.
	again := anon.Do("POST", "/public/properties/"+h.Slug+"/bookings", body, "Idempotency-Key", "booking-key-0001").Must(t, 201)
	if again.Str("bookingReference") != bk.Str("bookingReference") {
		t.Fatalf("replay returned a different booking")
	}
	if n := e.QueryInt(`SELECT count(*) FROM reservations`); n != 1 {
		t.Fatalf("expected 1 reservation, got %d", n)
	}
	if n := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment'`); n != 1 {
		t.Fatalf("expected 1 payment entry, got %d", n)
	}
	lk := anon.Do("POST", "/public/reservation-lookup", map[string]any{"bookingReference": bk.Str("bookingReference"), "email": "ADA@example.com"}).Must(t, 200)
	if lk.Str("guestName") != "Ada L." {
		t.Fatalf("unexpected lookup: %s", lk.Raw)
	}
	anon.Do("POST", "/public/reservation-lookup", map[string]any{"bookingReference": bk.Str("bookingReference"), "email": "eve@example.com"}).Must(t, 404)
	av = anon.Do("GET", "/public/properties/"+h.Slug+"/availability?arrival=2026-03-11&departure=2026-03-13&adults=1", nil).Must(t, 200)
	if av.Num("roomTypes.1.availableCount") != 0 {
		t.Fatalf("rooms should be sold: %s", av.Raw)
	}
}
