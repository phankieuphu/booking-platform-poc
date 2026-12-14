package integration_test

import (
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// Guest profiles are tenant-owned but property-scoped for staff. Matching by name and email must
// never cross that boundary, and unverified public checkout details must never touch an existing profile.
func TestGuestMatchingRespectsPropertyBoundariesAndUnverifiedCheckout(t *testing.T) {
	e := testutil.NewEnv(t)
	b, a := standardHotel(t, e, "gm")
	other := b.CreateHotel(t, testutil.HotelSpec{Slug: "gm-other", Types: []testutil.TypeSpec{{Code: "STD", Rate: 9000, Adults: 2, Rooms: []string{"1"}}}})
	deskA, _ := addStaff(t, e, b.Owner, "desk-a@gm.test", "Receptionist", a.ID)
	deskB, _ := addStaff(t, e, b.Owner, "desk-b@gm.test", "Receptionist", other.ID)

	// Property A records a guest with private details.
	g := deskA.Do("POST", a.Base()+"/guests", map[string]any{"firstName": "Grace", "lastName": "Hopper", "email": "grace@example.com",
		"phone": "+1-555-0100", "documentNumber": "P1234567", "notes": "VIP; allergy"}).Must(t, 201)
	guestA := g.Str("guestId")
	profileUnchanged := func() {
		t.Helper()
		if e.QueryInt(`SELECT count(*) FROM guests WHERE id = $1 AND phone = '+1-555-0100' AND document_number = 'P1234567'`, guestA) != 1 {
			t.Fatalf("guest A's profile was modified")
		}
	}

	// 1. Public checkout with the same name and email, but a different phone, creates a separate profile.
	anon := e.Anon()
	hold := anon.Do("POST", "/public/properties/"+a.Slug+"/holds", map[string]any{"arrival": "2026-03-10", "departure": "2026-03-11", "adults": 1,
		"roomLines": []any{map[string]any{"roomTypeId": a.Types["STD"], "quantity": 1}}}).Must(t, 201)
	bk := anon.Do("POST", "/public/properties/"+a.Slug+"/bookings", map[string]any{"holdToken": hold.Str("holdToken"),
		"primaryGuest": map[string]any{"firstName": "Grace", "lastName": "Hopper", "email": "grace@example.com", "phone": "+1-555-9999"}},
		"Idempotency-Key", "guest-match-public-1").Must(t, 201)
	profileUnchanged()
	if n := e.QueryInt(`SELECT count(*) FROM reservation_guests WHERE guest_id = $1`, guestA); n != 0 {
		t.Fatalf("public checkout linked the existing profile to its booking (%d links)", n)
	}
	if n := e.QueryInt(`SELECT count(*) FROM guests g JOIN reservations r ON r.primary_guest_id = g.id
		WHERE r.booking_reference = $1 AND g.phone = '+1-555-9999'`, bk.Str("bookingReference")); n != 1 {
		t.Fatalf("checkout contact details should stay on the booking's own guest record")
	}

	// 2. Staff at another property creating the same name/email gets a new profile, not A's private one.
	gb := deskB.Do("POST", other.Base()+"/guests", map[string]any{"firstName": "Grace", "lastName": "Hopper", "email": "grace@example.com",
		"phone": "+1-555-2222"}).Must(t, 201)
	if gb.Str("guestId") == guestA {
		t.Fatalf("staff at property B matched property A's guest profile")
	}
	if v := testutil.Get(gb.Body, "documentNumber"); v != nil {
		t.Fatalf("property B can see property A's document number: %v", v)
	}
	profileUnchanged()

	// 3. A staff reservation at B with the same details does not link A's profile either.
	staffBooking(t, deskB, other, "2026-03-10", "2026-03-11", []map[string]any{line(other.Types["STD"], "")}, nil).Must(t, 201)
	if n := e.QueryInt(`SELECT count(*) FROM reservation_guests WHERE guest_id = $1`, guestA); n != 0 {
		t.Fatalf("staff booking at B linked property A's guest (%d links)", n)
	}

	// 4. Supplying A's guest ID directly at B is rejected, as primary or additional guest.
	body := map[string]any{"source": "walk_in", "arrival": "2026-03-12", "departure": "2026-03-13", "adults": 1,
		"primaryGuest": map[string]any{"guestId": guestA}, "roomLines": []any{line(other.Types["STD"], "")}}
	deskB.Do("POST", other.Base()+"/reservations", body).Must(t, 422)
	body["primaryGuest"] = map[string]any{"firstName": "Alan", "lastName": "Turing"}
	body["additionalGuestIds"] = []string{guestA}
	deskB.Do("POST", other.Base()+"/reservations", body).Must(t, 422)
	deskB.Do("GET", other.Base()+"/guests/"+guestA, nil).Must(t, 404)

	// 5. At property A, staff still reuse the visible profile.
	again := deskA.Do("POST", a.Base()+"/guests", map[string]any{"firstName": "grace", "lastName": "HOPPER", "email": "Grace@Example.com"}).Must(t, 201)
	if again.Str("guestId") != guestA {
		t.Fatalf("staff at A should reuse the visible guest, got %s", again.Raw)
	}
}
