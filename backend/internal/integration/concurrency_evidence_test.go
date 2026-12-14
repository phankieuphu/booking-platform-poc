package integration_test

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// TestConcurrencyEvidence measures the four invariants under higher contention than the regular
// tests and records latency percentiles. It runs only with CONCURRENCY_EVIDENCE=1 and writes a
// Markdown table to CONCURRENCY_REPORT (default: stdout via t.Log). See docs/testing/concurrency.md.
func TestConcurrencyEvidence(t *testing.T) {
	if os.Getenv("CONCURRENCY_EVIDENCE") != "1" {
		t.Skip("set CONCURRENCY_EVIDENCE=1 to run the concurrency measurement")
	}
	e := testutil.NewEnv(t)
	var rows []string
	record := func(name string, workers, requests int, ok, conflict int, invariant string, lat []time.Duration, wall time.Duration) {
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		p := func(q float64) string {
			return fmt.Sprintf("%.1f", float64(lat[min(len(lat)-1, int(q*float64(len(lat))))].Microseconds())/1000)
		}
		rows = append(rows, fmt.Sprintf("| %s | %d | %d | %d | %d | %s | %s | %s | %s | %.0f |", name, workers, requests, ok, conflict,
			invariant, p(0.50), p(0.95), p(0.99), float64(requests)/wall.Seconds()))
	}
	// fire runs n requests with the given worker count and returns statuses and latencies.
	fire := func(workers, n int, do func(i int) int) ([]int, []time.Duration, time.Duration) {
		statuses, lat := make([]int, n), make([]time.Duration, n)
		jobs := make(chan int)
		var wg sync.WaitGroup
		start := time.Now()
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					t0 := time.Now()
					statuses[i] = do(i)
					lat[i] = time.Since(t0)
				}
			}()
		}
		for i := 0; i < n; i++ {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		return statuses, lat, time.Since(start)
	}
	count := func(s []int, code int) int {
		n := 0
		for _, v := range s {
			if v == code {
				n++
			}
		}
		return n
	}
	unexpected := func(s []int, allowed ...int) {
		for _, v := range s {
			ok := false
			for _, a := range allowed {
				ok = ok || v == a
			}
			if !ok {
				t.Fatalf("unexpected status %d", v)
			}
		}
	}

	// 1. Last room: 100 simultaneous holds for a single physical room.
	b := e.Register("bench")
	one := b.CreateHotel(t, testutil.HotelSpec{Slug: "bench-one", Types: []testutil.TypeSpec{{Code: "ONE", Rate: 10000, Rooms: []string{"1"}}}})
	anon := e.Anon()
	hold := func(h *testutil.Hotel, code, arrival, departure string) func(int) int {
		return func(int) int {
			return anon.Do("POST", "/public/properties/"+h.Slug+"/holds", map[string]any{"arrival": arrival, "departure": departure, "adults": 1,
				"roomLines": []any{map[string]any{"roomTypeId": h.Types[code], "quantity": 1}}}).Status
		}
	}
	s, lat, wall := fire(100, 100, hold(one, "ONE", "2026-03-20", "2026-03-23"))
	unexpected(s, 201, 409)
	held := e.QueryInt(`SELECT count(*) FROM room_allocations WHERE status = 'held'`)
	if count(s, 201) != 1 || held != 1 {
		t.Fatalf("last room: %d won, %d allocations", count(s, 201), held)
	}
	record("Last room: holds on 1 room", 100, 100, count(s, 201), count(s, 409), fmt.Sprintf("1 winner, %d blocking allocation", held), lat, wall)

	// 2. Finite inventory: 200 holds at 50 workers for 10 rooms of one type.
	rooms := make([]string, 10)
	for i := range rooms {
		rooms[i] = fmt.Sprintf("%d", 100+i)
	}
	ten := b.CreateHotel(t, testutil.HotelSpec{Slug: "bench-ten", Types: []testutil.TypeSpec{{Code: "STD", Rate: 10000, Rooms: rooms}}})
	s, lat, wall = fire(50, 200, hold(ten, "STD", "2026-04-01", "2026-04-04"))
	unexpected(s, 201, 409)
	overlaps := e.QueryInt(`SELECT count(*) FROM room_allocations a JOIN room_allocations b ON a.room_id = b.room_id AND a.id < b.id
		AND a.stay && b.stay AND a.status IN ('held','confirmed','in_house') AND b.status IN ('held','confirmed','in_house')`)
	if count(s, 201) != 10 || overlaps != 0 {
		t.Fatalf("ten rooms: %d won, %d overlaps", count(s, 201), overlaps)
	}
	record("10 rooms: holds", 50, 200, count(s, 201), count(s, 409), "10 winners, 0 overlapping allocations", lat, wall)

	// 3. Stock: 100 concurrent deductions of 3 against a balance of 100.
	it := seedInventoryTenant(t, e, "benchinv")
	cat := seedCatalog(t, it, 0)
	move(it.Client, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 100, "toLocationId": cat.Main, "reason": "x"}).Must(t, 201)
	s, lat, wall = fire(100, 100, func(int) int {
		return move(it.Client, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 3,
			"fromLocationId": cat.Main, "departmentId": cat.Dept, "reason": "bench"}).Status
	})
	unexpected(s, 201, 409)
	bal := balanceAt(t, it, cat.Main)
	ledger := e.QueryInt(`SELECT sum(direction * quantity)::bigint FROM stock_movements WHERE tenant_id = $1`, it.TenantID)
	if count(s, 201) != 33 || bal != "1" || ledger != 1 {
		t.Fatalf("stock: %d ok, balance %s, ledger %d", count(s, 201), bal, ledger)
	}
	record("Stock: deduct 3 from 100", 100, 100, count(s, 201), count(s, 409), "33 succeed, balance 1 = ledger sum, never negative", lat, wall)

	// 4. Payment replay: 100 concurrent identical submissions with one idempotency key.
	f := newBillingFixture(t, e, "benchpay")
	s, lat, wall = fire(100, 100, func(int) int { return f.pay("bench-replay-1", cash(2500)).Status })
	unexpected(s, 201)
	ops := e.QueryInt(`SELECT count(*) FROM payment_operations WHERE amount_minor = 2500`)
	entries := e.QueryInt(`SELECT count(*) FROM folio_entries WHERE entry_type = 'payment' AND amount_minor = 2500`)
	if ops != 1 || entries != 1 {
		t.Fatalf("payment replay: %d operations, %d entries", ops, entries)
	}
	record("Payment replay: same key", 100, 100, count(s, 201), 0, "1 operation, 1 financial entry", lat, wall)

	// 5. Read path: 1000 availability searches at 25 workers (Redis cache when TEST_REDIS_URL is set).
	s, lat, wall = fire(25, 1000, func(i int) int {
		day := 10 + i%10
		return anon.Do("GET", fmt.Sprintf("/public/properties/%s/availability?arrival=2026-05-%02d&departure=2026-05-%02d&adults=1", ten.Slug, day, day+2), nil).Status
	})
	unexpected(s, 200)
	record("Availability search (read)", 25, 1000, count(s, 200), 0, "n/a", lat, wall)

	redis := "disabled"
	if os.Getenv("TEST_REDIS_URL") != "" {
		redis = "enabled"
	}
	out := strings.Join([]string{
		fmt.Sprintf("Measured %s · Go %s · %s/%s · GOMAXPROCS=%d · Redis %s · in-process API (httptest) against local PostgreSQL",
			time.Now().UTC().Format(time.RFC3339), runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), redis),
		"",
		"| Scenario | Workers | Requests | 2xx | 409 | Invariant check | p50 ms | p95 ms | p99 ms | req/s |",
		"|---|---|---|---|---|---|---|---|---|---|",
		strings.Join(rows, "\n"),
	}, "\n")
	if path := os.Getenv("CONCURRENCY_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(out+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("\n" + out)
}
