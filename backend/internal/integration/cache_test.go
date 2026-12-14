package integration_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/config"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// A Redis outage must not affect correctness: availability, holds, and bookings fall back to
// PostgreSQL, and readiness reports Redis as degraded without failing.
func TestRedisOutageDegradesGracefully(t *testing.T) {
	e := testutil.NewEnvWithRedis(t, "redis://127.0.0.1:1/0", nil)
	_, h := standardHotel(t, e, "noredis")
	anon := e.Anon()
	anon.Do("GET", "/public/properties/"+h.Slug+"/availability?arrival=2026-03-10&departure=2026-03-11&adults=1", nil).Must(t, 200)
	bk := bookOnline(t, e, h, "sim_approve", "no-redis-booking-1").Must(t, 201)
	if bk.Str("paymentState") != "paid" {
		t.Fatalf("booking should complete without Redis: %s", bk.Raw)
	}
	res, err := http.Get(e.Server.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != 200 || testutil.Get(body, "checks.redis") != "degraded" {
		t.Fatalf("readiness should stay up with Redis degraded: %d %v", res.StatusCode, body)
	}
}

func TestReservationLookupIsRateLimited(t *testing.T) {
	e := testutil.NewEnvWithRedis(t, "", func(c *config.Config) { c.LookupRateLimit = 3 })
	for i := 0; i < 3; i++ {
		e.Anon().Do("POST", "/public/reservation-lookup", map[string]any{"bookingReference": "HB-0000-0000-0000", "email": "x@example.com"}).Must(t, 404)
	}
	r := e.Anon().Do("POST", "/public/reservation-lookup", map[string]any{"bookingReference": "HB-0000-0000-0000", "email": "x@example.com"}).Must(t, 429)
	if problemCode(r) != "RATE_LIMITED" {
		t.Fatalf("unexpected %s", r.Raw)
	}
}
