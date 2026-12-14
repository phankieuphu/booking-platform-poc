// Package booking implements availability, holds, customer and staff bookings, reservation
// changes, stay operations (check-in, transfer, check-out, no-show), guests, and reservation lookup.
package booking

import (
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// SeasonalRule adjusts a nightly rate on matching dates.
type SeasonalRule struct {
	ID         uuid.UUID
	RoomTypeID *uuid.UUID
	RatePlanID *uuid.UUID
	From, To   time.Time // half-open
	DaysOfWeek int       // bit (ISO weekday - 1)
	Kind       string    // percent (basis points) | amount (minor units) | override (minor units)
	Value      int64
	Priority   int
}

func (r SeasonalRule) applies(night time.Time, roomTypeID uuid.UUID, ratePlanID *uuid.UUID) bool {
	if night.Before(r.From) || !night.Before(r.To) {
		return false
	}
	if r.RoomTypeID != nil && *r.RoomTypeID != roomTypeID {
		return false
	}
	if r.RatePlanID != nil && (ratePlanID == nil || *r.RatePlanID != *ratePlanID) {
		return false
	}
	iso := int(night.Weekday()+6) % 7 // Monday = 0
	return r.DaysOfWeek&(1<<iso) != 0
}

// NightlyRate applies the single highest-priority matching rule to a base rate. Rules may be
// scoped to a room type and/or a rate plan. Ties go to the rule with the greater ID (the most
// recently created). Rates never go below zero.
func NightlyRate(base int64, night time.Time, roomTypeID uuid.UUID, ratePlanID *uuid.UUID, rules []SeasonalRule) (int64, string) {
	var best *SeasonalRule
	for i := range rules {
		r := &rules[i]
		if !r.applies(night, roomTypeID, ratePlanID) {
			continue
		}
		if best == nil || r.Priority > best.Priority || (r.Priority == best.Priority && r.ID.String() > best.ID.String()) {
			best = r
		}
	}
	if best == nil {
		return base, "base"
	}
	rate := base
	switch best.Kind {
	case "percent":
		rate = base + money.ApplyBps(base, best.Value)
	case "amount":
		rate = base + best.Value
	case "override":
		rate = best.Value
	}
	if rate < 0 {
		rate = 0
	}
	return rate, "seasonal:" + best.ID.String()
}

// Discount is a staff-authorised discount on a reservation.
type Discount struct {
	Kind   string `json:"kind"` // percent (basis points) | amount (minor units)
	Value  int64  `json:"value"`
	Reason string `json:"reason"`
}

// Night is one priced night of one room line. RateMinor is the tax-exclusive room charge; the
// tax inputs (list rate, rate, mode) are persisted so every amount can be explained later. Quotes
// stored on holds created before migration 0008 have no tax inputs (TaxMode is empty).
type Night struct {
	Date          time.Time
	RateMinor     int64
	DiscountMinor int64
	TaxMinor      int64
	Source        string
	ListRateMinor int64
	TaxRateBps    int64
	TaxMode       string
}

// applyTax replaces the night's list rate with the tax-exclusive room charge and sets its tax.
func (n *Night) applyTax(tax policy.TaxRule) {
	t := policy.ApplyTax(n.RateMinor, n.DiscountMinor, tax)
	n.ListRateMinor, n.RateMinor, n.TaxMinor, n.TaxRateBps, n.TaxMode = t.ListRateMinor, t.RateMinor, t.TaxMinor, t.RateBps, t.Mode
}

// QuoteLine is one room in a quote.
type QuoteLine struct {
	LineNo     int
	RoomTypeID uuid.UUID
	RatePlanID *uuid.UUID
	Adults     int
	Children   int
	BaseRate   int64
	Nights     []Night
}

// Totals are the aggregate amounts of a quote.
type Totals struct {
	Room     int64
	Discount int64
	Fee      int64
	Tax      int64
	Grand    int64
}

// PriceLines prices every night of every line from its base rate and the seasonal rules, applies
// an optional discount, and computes tax on the discounted rate with the applicable policy's tax
// rule (exclusive or inclusive, rounded per night). All arithmetic is in minor units.
func PriceLines(lines []QuoteLine, arrival, departure time.Time, rules []SeasonalRule, discount *Discount, tax policy.TaxRule) ([]QuoteLine, Totals) {
	out := make([]QuoteLine, len(lines))
	for i, l := range lines {
		l.Nights = nil
		for _, d := range dates.Nights(arrival, departure) {
			rate, src := NightlyRate(l.BaseRate, d, l.RoomTypeID, l.RatePlanID, rules)
			l.Nights = append(l.Nights, Night{Date: d, RateMinor: rate, Source: src})
		}
		out[i] = l
	}
	applyDiscount(out, discount)
	var t Totals
	for i := range out {
		for j := range out[i].Nights {
			n := &out[i].Nights[j]
			n.applyTax(tax)
			t.Room += n.RateMinor
			t.Discount += n.DiscountMinor
			t.Tax += n.TaxMinor
		}
	}
	t.Grand = t.Room - t.Discount + t.Fee + t.Tax
	return out, t
}

// applyDiscount spreads a discount across nights. Percent discounts apply per night. Fixed
// amounts are capped at the room total and allocated in proportion to each night's rate using
// the largest-remainder method, so the parts sum exactly to the discount.
func applyDiscount(lines []QuoteLine, d *Discount) {
	if d == nil || d.Value <= 0 {
		return
	}
	type ref struct{ i, j int }
	var refs []ref
	var total int64
	for i := range lines {
		for j := range lines[i].Nights {
			refs = append(refs, ref{i, j})
			total += lines[i].Nights[j].RateMinor
		}
	}
	if total == 0 {
		return
	}
	if d.Kind == "percent" {
		bps := d.Value
		if bps > 10000 {
			bps = 10000
		}
		for _, r := range refs {
			n := &lines[r.i].Nights[r.j]
			n.DiscountMinor = min(money.ApplyBps(n.RateMinor, bps), n.RateMinor)
		}
		return
	}
	amount := min(d.Value, total)
	type part struct {
		r   ref
		rem int64
	}
	parts := make([]part, len(refs))
	var allocated int64
	for k, r := range refs {
		rate := lines[r.i].Nights[r.j].RateMinor
		share := amount * rate / total
		lines[r.i].Nights[r.j].DiscountMinor = share
		allocated += share
		parts[k] = part{r, amount * rate % total}
	}
	sort.SliceStable(parts, func(a, b int) bool { return parts[a].rem > parts[b].rem })
	for k := 0; allocated < amount; k = (k + 1) % len(parts) {
		n := &lines[parts[k].r.i].Nights[parts[k].r.j]
		if n.DiscountMinor < n.RateMinor {
			n.DiscountMinor++
			allocated++
		}
	}
}
