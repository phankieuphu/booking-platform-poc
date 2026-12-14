package booking

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
)

var (
	std = uuid.MustParse("01900000-0000-7000-8000-000000000001")
	dlx = uuid.MustParse("01900000-0000-7000-8000-000000000002")
)

func d(s string) time.Time { return dates.MustParse(s) }

func exclusive(bps int64) policy.TaxRule {
	return policy.TaxRule{Mode: policy.TaxExclusive, RateBps: bps, Rounding: policy.RoundingPerNight}
}

func TestNightlyRateAppliesHighestPriorityMatchingRule(t *testing.T) {
	rules := []SeasonalRule{
		{ID: uuid.MustParse("01900000-0000-7000-8000-0000000000a1"), From: d("2026-07-01"), To: d("2026-09-01"), DaysOfWeek: 127, Kind: "percent", Value: 2500, Priority: 1},
		{ID: uuid.MustParse("01900000-0000-7000-8000-0000000000a2"), RoomTypeID: &dlx, From: d("2026-07-01"), To: d("2026-09-01"), DaysOfWeek: 127, Kind: "override", Value: 30000, Priority: 5},
		// Weekend-only (Friday=16, Saturday=32) surcharge with the highest priority.
		{ID: uuid.MustParse("01900000-0000-7000-8000-0000000000a3"), From: d("2026-07-01"), To: d("2026-09-01"), DaysOfWeek: 16 | 32, Kind: "amount", Value: 1500, Priority: 9},
	}
	cases := []struct {
		name   string
		night  string
		rt     uuid.UUID
		want   int64
		source string
	}{
		{"outside season uses base", "2026-06-30", std, 10000, "base"},
		{"weekday percent uplift", "2026-07-01", std, 12500, "seasonal:01900000-0000-7000-8000-0000000000a1"},
		{"room-type override beats percent", "2026-07-01", dlx, 30000, "seasonal:01900000-0000-7000-8000-0000000000a2"},
		{"weekend surcharge beats override", "2026-07-03", dlx, 11500, "seasonal:01900000-0000-7000-8000-0000000000a3"},
		{"end date is exclusive", "2026-09-01", std, 10000, "base"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, src := NightlyRate(10000, d(tc.night), tc.rt, nil, rules)
			if got != tc.want || src != tc.source {
				t.Fatalf("got %d (%s), want %d (%s)", got, src, tc.want, tc.source)
			}
		})
	}
}

func TestNightlyRateRespectsRatePlanScopeAndFloorsAtZero(t *testing.T) {
	plan := uuid.MustParse("01900000-0000-7000-8000-0000000000b1")
	other := uuid.MustParse("01900000-0000-7000-8000-0000000000b2")
	rules := []SeasonalRule{
		{ID: uuid.New(), RatePlanID: &plan, From: d("2026-01-01"), To: d("2027-01-01"), DaysOfWeek: 127, Kind: "amount", Value: -50000},
	}
	if got, _ := NightlyRate(10000, d("2026-05-05"), std, &plan, rules); got != 0 {
		t.Fatalf("negative rate must floor at zero, got %d", got)
	}
	if got, _ := NightlyRate(10000, d("2026-05-05"), std, &other, rules); got != 10000 {
		t.Fatalf("rule scoped to another plan must not apply, got %d", got)
	}
	if got, _ := NightlyRate(10000, d("2026-05-05"), std, nil, rules); got != 10000 {
		t.Fatalf("plan-scoped rule must not apply to base rate, got %d", got)
	}
}

func TestPriceLinesPercentDiscountAndTaxRounding(t *testing.T) {
	lines := []QuoteLine{{LineNo: 1, RoomTypeID: std, BaseRate: 9999}}
	priced, totals := PriceLines(lines, d("2026-03-10"), d("2026-03-12"), nil, &Discount{Kind: "percent", Value: 1250}, exclusive(825))
	// 12.5% of 9999 = 1249.875 -> 1250; taxable 8749 * 8.25% = 721.79 -> 722
	for _, n := range priced[0].Nights {
		if n.RateMinor != 9999 || n.DiscountMinor != 1250 || n.TaxMinor != 722 {
			t.Fatalf("unexpected night %+v", n)
		}
	}
	if totals.Room != 19998 || totals.Discount != 2500 || totals.Tax != 1444 || totals.Grand != 19998-2500+1444 {
		t.Fatalf("unexpected totals %+v", totals)
	}
}

func TestPriceLinesFixedDiscountAllocatesExactly(t *testing.T) {
	lines := []QuoteLine{{LineNo: 1, RoomTypeID: std, BaseRate: 10000}, {LineNo: 2, RoomTypeID: dlx, BaseRate: 20000}}
	priced, totals := PriceLines(lines, d("2026-03-10"), d("2026-03-13"), nil, &Discount{Kind: "amount", Value: 1001}, exclusive(0))
	var sum int64
	for _, l := range priced {
		for _, n := range l.Nights {
			if n.DiscountMinor > n.RateMinor || n.DiscountMinor < 0 {
				t.Fatalf("invalid discount %+v", n)
			}
			sum += n.DiscountMinor
		}
	}
	if sum != 1001 || totals.Discount != 1001 {
		t.Fatalf("discount parts must sum exactly to 1001, got %d / %d", sum, totals.Discount)
	}
	// Proportional: deluxe nights (2/3 of revenue) carry about 2/3 of the discount.
	var dlxPart int64
	for _, n := range priced[1].Nights {
		dlxPart += n.DiscountMinor
	}
	if dlxPart < 665 || dlxPart > 669 {
		t.Fatalf("expected proportional allocation, deluxe got %d", dlxPart)
	}
}

func TestPriceLinesFixedDiscountCappedAtRoomTotal(t *testing.T) {
	_, totals := PriceLines([]QuoteLine{{LineNo: 1, RoomTypeID: std, BaseRate: 5000}}, d("2026-03-10"), d("2026-03-11"), nil,
		&Discount{Kind: "amount", Value: 999999}, exclusive(1000))
	if totals.Discount != 5000 || totals.Tax != 0 || totals.Grand != 0 {
		t.Fatalf("discount must cap at room total: %+v", totals)
	}
}

func TestDistributeParty(t *testing.T) {
	types := map[uuid.UUID]RoomType{
		std: {ID: std, MaxAdults: 2, MaxChildren: 0, MaxOccupancy: 2},
		dlx: {ID: dlx, MaxAdults: 2, MaxChildren: 2, MaxOccupancy: 4},
	}
	lines := []QuoteLine{{LineNo: 1, RoomTypeID: std}, {LineNo: 2, RoomTypeID: dlx}}
	if err := distributeParty(lines, types, 3, 2); err != nil {
		t.Fatalf("party should fit: %v", err)
	}
	if lines[0].Adults+lines[1].Adults != 3 || lines[1].Children != 2 || lines[0].Children != 0 {
		t.Fatalf("unexpected distribution %+v", lines)
	}
	if err := distributeParty([]QuoteLine{{LineNo: 1, RoomTypeID: std}, {LineNo: 2, RoomTypeID: std}}, types, 1, 0); err == nil {
		t.Fatal("each room needs an adult")
	}
	if err := distributeParty([]QuoteLine{{LineNo: 1, RoomTypeID: std}}, types, 2, 1); err == nil {
		t.Fatal("children cannot exceed capacity")
	}
}

func TestPriceLinesInclusiveTaxKeepsGuestPrice(t *testing.T) {
	inclusive := policy.TaxRule{Mode: policy.TaxInclusive, RateBps: 1000, Rounding: policy.RoundingPerNight}
	priced, totals := PriceLines([]QuoteLine{{LineNo: 1, RoomTypeID: std, BaseRate: 10000}}, d("2026-03-10"), d("2026-03-13"), nil,
		&Discount{Kind: "percent", Value: 1000}, inclusive)
	// 10% off 10,000 = 9,000 gross; tax extracted = 9,000 - round(9,000 * 10000 / 11000) = 9,000 - 8,182 = 818.
	for _, n := range priced[0].Nights {
		if n.ListRateMinor != 10000 || n.DiscountMinor != 1000 || n.TaxMinor != 818 || n.RateMinor != 9182 || n.TaxMode != policy.TaxInclusive {
			t.Fatalf("unexpected night %+v", n)
		}
		if n.RateMinor-n.DiscountMinor+n.TaxMinor != 9000 {
			t.Fatalf("guest price changed: %+v", n)
		}
	}
	if totals.Grand != 27000 || totals.Tax != 3*818 || totals.Room-totals.Discount != 3*8182 {
		t.Fatalf("unexpected totals %+v", totals)
	}
}
