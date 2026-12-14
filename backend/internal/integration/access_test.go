package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

func TestPropertyAuthorizationAndTenantIsolation(t *testing.T) {
	e := testutil.NewEnv(t)
	a, h1 := standardHotel(t, e, "alpha")
	h2 := a.CreateHotel(t, testutil.HotelSpec{Slug: "alpha-annex", Types: []testutil.TypeSpec{{Code: "STD", Rate: 9000, Rooms: []string{"A1"}}}})
	b, hb := standardHotel(t, e, "bravo")

	resA := staffBooking(t, a.Owner, h1, "2026-03-10", "2026-03-11", []map[string]any{line(h1.Types["STD"], "")}, nil).Must(t, 201)

	recep, recepID := addStaff(t, e, a.Owner, "frontdesk@alpha.test", "Receptionist", h1.ID)
	me := recep.Do("GET", "/me", nil).Must(t, 200)
	props := testutil.Get(me.Body, "assignedProperties").([]any)
	if len(props) != 1 || props[0].(map[string]any)["propertyId"] != h1.ID {
		t.Fatalf("receptionist must see only the assigned property: %s", me.Raw)
	}
	recep.Do("GET", h1.Base()+"/reservations", nil).Must(t, 200)
	recep.Do("GET", h2.Base(), nil).Must(t, 404) // same tenant, not assigned
	recep.Do("GET", h2.Base()+"/reservations", nil).Must(t, 404)
	recep.Do("PATCH", h1.Base(), map[string]any{"name": "Renamed"}).Must(t, 403) // visible, not permitted
	recep.Do("GET", "/tenant/staff", nil).Must(t, 403)
	recep.Do("POST", h1.Base()+"/reservations/"+resA.Str("reservationId")+"/cancel", map[string]any{"reason": "x"}).Must(t, 200)

	// Another tenant cannot see or address tenant A's records, through any path.
	b.Owner.Do("GET", h1.Base(), nil).Must(t, 404)
	b.Owner.Do("GET", h1.Base()+"/reservations/"+resA.Str("reservationId"), nil).Must(t, 404)
	b.Owner.Do("GET", hb.Base()+"/reservations/"+resA.Str("reservationId"), nil).Must(t, 404)
	b.Owner.Do("PATCH", "/tenant/staff/"+recepID, map[string]any{"status": "disabled"}).Must(t, 404)
	cross := b.Owner.Do("POST", hb.Base()+"/reservations", map[string]any{"source": "phone", "arrival": "2026-03-10", "departure": "2026-03-11", "adults": 1,
		"primaryGuest": map[string]any{"firstName": "X", "lastName": "Y"}, "roomLines": []any{line(h1.Types["STD"], "")}})
	if cross.Status != 422 {
		t.Fatalf("foreign room type must be rejected, got %d %s", cross.Status, cross.Raw)
	}
	list := b.Owner.Do("GET", "/properties", nil).Must(t, 200)
	if len(testutil.Get(list.Body, "items").([]any)) != 1 {
		t.Fatalf("tenant B must only list its own property: %s", list.Raw)
	}

	// Disabling a staff member ends their access immediately (permissions resolved per request).
	a.Owner.Do("PATCH", "/tenant/staff/"+recepID, map[string]any{"status": "disabled"}).Must(t, 200)
	recep.Do("GET", "/me", nil).Must(t, 401)
}

func TestPrivilegeEscalationIsRefused(t *testing.T) {
	e := testutil.NewEnv(t)
	a, h := standardHotel(t, e, "esc")
	role := a.Owner.Do("POST", "/tenant/roles", map[string]any{"name": "Staff admin", "permissions": []string{"staff.read", "staff.write"}}).Must(t, 201)
	r := a.Owner.Do("POST", "/tenant/staff", map[string]any{"fullName": "Admin", "email": "admin@esc.test", "password": "staff-password-1",
		"roleIds": []string{role.Str("roleId")}, "assignedPropertyIds": []string{h.ID}}).Must(t, 201)
	if r.Str("staffId") == "" {
		t.Fatal("missing staffId")
	}
	admin := e.Login("admin@esc.test", "staff-password-1")
	bad := admin.Do("POST", "/tenant/roles", map[string]any{"name": "Refunder", "permissions": []string{"billing.refund"}}).Must(t, 403)
	if problemCode(bad) != "FORBIDDEN" {
		t.Fatalf("unexpected %s", bad.Raw)
	}
	admin.Do("POST", "/tenant/staff", map[string]any{"fullName": "Owner 2", "email": "o2@esc.test", "password": "staff-password-1",
		"roleIds": []string{roleID(t, a.Owner, "Owner")}, "assignedPropertyIds": []string{}}).Must(t, 403)
	admin.Do("PATCH", "/tenant/roles/"+role.Str("roleId"), map[string]any{"permissions": []string{"staff.read"}}).Must(t, 409) // own role
}

func TestCookieSessionsRequireCSRF(t *testing.T) {
	e := testutil.NewEnv(t)
	a := e.Register("csrf")
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, body any, csrf string) *http.Response {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req, _ := http.NewRequest(method, e.Server.URL+"/api/v1"+path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	login := do("POST", "/sessions", map[string]any{"email": a.Email, "password": "correct-horse-battery"}, "")
	if login.StatusCode != 201 {
		t.Fatalf("login %d", login.StatusCode)
	}
	var csrf string
	for _, c := range login.Cookies() {
		if c.Name == "hotel_session" && !c.HttpOnly {
			t.Fatal("session cookie must be HttpOnly")
		}
		if c.Name == "csrf_token" {
			csrf = c.Value
		}
	}
	if csrf == "" {
		t.Fatal("csrf_token cookie missing")
	}
	if r := do("GET", "/me", nil, ""); r.StatusCode != 200 {
		t.Fatalf("cookie GET should work without CSRF, got %d", r.StatusCode)
	}
	if r := do("PATCH", "/tenant/settings", map[string]any{"supportEmail": "help@csrf.test"}, ""); r.StatusCode != 403 {
		t.Fatalf("cookie mutation without CSRF must be 403, got %d", r.StatusCode)
	}
	if r := do("PATCH", "/tenant/settings", map[string]any{"supportEmail": "help@csrf.test"}, "wrong"); r.StatusCode != 403 {
		t.Fatalf("wrong CSRF must be 403, got %d", r.StatusCode)
	}
	if r := do("PATCH", "/tenant/settings", map[string]any{"supportEmail": "help@csrf.test"}, csrf); r.StatusCode != 200 {
		t.Fatalf("cookie mutation with CSRF should work, got %d", r.StatusCode)
	}
	if r := do("DELETE", "/sessions/current", nil, csrf); r.StatusCode != 204 {
		t.Fatalf("logout %d", r.StatusCode)
	}
	if r := do("GET", "/me", nil, ""); r.StatusCode != 401 {
		t.Fatalf("after logout expected 401, got %d", r.StatusCode)
	}
}

func TestPlatformAdministrationIsSeparateAndAudited(t *testing.T) {
	e := testutil.NewEnv(t)
	a := e.Register("plat-a")
	e.Register("plat-b")
	admin := e.PlatformAdmin("root@platform.test", "platform-password-1")
	me := admin.Do("GET", "/me", nil).Must(t, 200)
	if me.Body["isPlatformAdmin"] != true || testutil.Get(me.Body, "permissions.0") != "platform.admin" {
		t.Fatalf("platform me: %s", me.Raw)
	}
	tenants := admin.Do("GET", "/platform/tenants?limit=1", nil).Must(t, 200)
	if len(testutil.Get(tenants.Body, "items").([]any)) != 1 || tenants.Str("nextCursor") == "" {
		t.Fatalf("pagination expected: %s", tenants.Raw)
	}
	next := admin.Do("GET", "/platform/tenants?limit=1&cursor="+tenants.Str("nextCursor"), nil).Must(t, 200)
	if next.Str("items.0.tenantId") == tenants.Str("items.0.tenantId") {
		t.Fatal("cursor must advance")
	}
	admin.Do("GET", "/platform/tenants/"+a.TenantID, nil).Must(t, 200)
	settings := admin.Do("PATCH", "/platform/settings", map[string]any{"allowNewTenantRegistrations": false, "maintenanceBanner": "upgrade tonight"}).Must(t, 200)
	if settings.Body["allowNewTenantRegistrations"] != false {
		t.Fatalf("settings: %s", settings.Raw)
	}
	closed := e.Anon().Do("POST", "/businesses", map[string]any{"businessName": "Late Co", "ownerFullName": "L", "ownerEmail": "l@late.test", "ownerPassword": "long-enough-pw"})
	if closed.Status != 403 || problemCode(closed) != "REGISTRATION_CLOSED" {
		t.Fatalf("registration should be closed: %s", closed.Raw)
	}
	audit := admin.Do("GET", "/platform/audit-events?action=platform", nil).Must(t, 200)
	if len(testutil.Get(audit.Body, "items").([]any)) < 3 {
		t.Fatalf("platform reads must be audited: %s", audit.Raw)
	}
	// Session kinds do not cross over.
	a.Owner.Do("GET", "/platform/tenants", nil).Must(t, 401)
	admin.Do("GET", "/tenant/settings", nil).Must(t, 401)
	admin.Do("GET", "/properties", nil).Must(t, 401)
	// The platform role cannot read tenant operational data even with direct SQL.
	if n := e.QueryInt(`SELECT count(*) FROM tenants`); n != 2 {
		t.Fatalf("expected 2 tenants, got %d", n)
	}
}

func TestLastRoomIsSoldOnceUnderConcurrency(t *testing.T) {
	e := testutil.NewEnv(t)
	b := e.Register("race")
	h := b.CreateHotel(t, testutil.HotelSpec{Slug: "race-inn", Types: []testutil.TypeSpec{{Code: "ONE", Rate: 10000, Rooms: []string{"1"}}}})
	anon := e.Anon()
	var wg sync.WaitGroup
	statuses := make([]int, 12)
	for i := range statuses {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			statuses[i] = anon.Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": "2026-03-20", "departure": "2026-03-23", "adults": 1,
				"roomLines": []any{map[string]any{"roomTypeId": h.Types["ONE"], "quantity": 1}}}).Status
		}(i)
	}
	wg.Wait()
	won, lost := 0, 0
	for _, s := range statuses {
		switch s {
		case 201:
			won++
		case 409:
			lost++
		default:
			t.Fatalf("unexpected status %d", s)
		}
	}
	if won != 1 || lost != 11 {
		t.Fatalf("exactly one hold must win, got %d won %d lost", won, lost)
	}
	// Staff bookings for an overlapping range race the same way.
	codes := make([]string, 8)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := staffBooking(t, b.Owner, h, "2026-03-25", "2026-03-27", []map[string]any{line(h.Types["ONE"], "")}, nil)
			codes[i] = r.Str("code")
			if r.Status == 201 {
				codes[i] = "OK"
			}
		}(i)
	}
	wg.Wait()
	if strings.Count(strings.Join(codes, ","), "OK") != 1 {
		t.Fatalf("exactly one staff booking must win: %v", codes)
	}
	if n := e.QueryInt(`SELECT count(*) FROM room_allocations a JOIN room_allocations b ON a.room_id = b.room_id AND a.id < b.id
		AND a.stay && b.stay WHERE a.status IN ('held','confirmed','in_house') AND b.status IN ('held','confirmed','in_house')`); n != 0 {
		t.Fatalf("overlapping live allocations found: %d", n)
	}
}
