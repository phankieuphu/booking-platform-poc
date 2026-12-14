package reporting

import (
	"math"
	"time"
)

// Granularities accepted by the dashboard report.
const (
	Daily   = "daily"
	Weekly  = "weekly"
	Monthly = "monthly"
)

// Bucket is an inclusive business-date period [Start, End].
type Bucket struct {
	Start time.Time
	End   time.Time
}

// Buckets splits the inclusive range [from, to] into periods. Weekly buckets are ISO weeks
// (Monday start) and monthly buckets are calendar months; both are clipped to the range.
func Buckets(from, to time.Time, granularity string) []Bucket {
	var out []Bucket
	for start := from; !start.After(to); {
		var next time.Time
		switch granularity {
		case Weekly:
			offset := (int(start.Weekday()) + 6) % 7 // days since Monday
			next = start.AddDate(0, 0, 7-offset)
		case Monthly:
			next = time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		default:
			next = start.AddDate(0, 0, 1)
		}
		end := next.AddDate(0, 0, -1)
		if end.After(to) {
			end = to
		}
		out = append(out, Bucket{Start: start, End: end})
		start = next
	}
	return out
}

// Day holds the per-business-date inputs gathered from committed records.
type Day struct {
	Date         time.Time
	Occupied     int64
	Sellable     int64
	OutOfService int64
	Lodging      int64 // room charges minus room-category credits
	// OccupiedRevenue and UnoccupiedRevenue split Lodging by occupancy (stay_night basis only).
	OccupiedRevenue   int64
	UnoccupiedRevenue int64
	Fees              int64
	Tax               int64
	Payments          int64
	Refunds           int64
}

// Totals are summed numerators and denominators for a period.
type Totals struct {
	Occupied     int64
	Sellable     int64
	OutOfService int64
	Lodging      int64
	Fees         int64
	Tax          int64
	Payments     int64
	Refunds      int64
	// OccupiedRevenue and UnoccupiedRevenue are only populated on the stay_night basis.
	OccupiedRevenue   int64
	UnoccupiedRevenue int64
}

// Add accumulates a day.
func (t *Totals) Add(d Day) {
	t.Occupied += d.Occupied
	t.Sellable += d.Sellable
	t.OutOfService += d.OutOfService
	t.Lodging += d.Lodging
	t.Fees += d.Fees
	t.Tax += d.Tax
	t.Payments += d.Payments
	t.Refunds += d.Refunds
	t.OccupiedRevenue += d.OccupiedRevenue
	t.UnoccupiedRevenue += d.UnoccupiedRevenue
}

// Aggregate sums days into buckets. Days outside every bucket are ignored.
func Aggregate(days []Day, buckets []Bucket) []Totals {
	out := make([]Totals, len(buckets))
	for _, d := range days {
		for i, b := range buckets {
			if !d.Date.Before(b.Start) && !d.Date.After(b.End) {
				out[i].Add(d)
				break
			}
		}
	}
	return out
}

// DivRound divides integer minor units, rounding half away from zero. It returns nil when the
// denominator is zero (the metric is undefined rather than zero).
func DivRound(num, den int64) *int64 {
	if den == 0 {
		return nil
	}
	neg := (num < 0) != (den < 0)
	n, d := abs(num), abs(den)
	q := (2*n + d) / (2 * d)
	if neg {
		q = -q
	}
	return &q
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// ADR is lodging revenue per occupied room night (legacy basis).
func ADR(t Totals) *int64 { return DivRound(t.Lodging, t.Occupied) }

// ADRFor applies the basis: on stay_night the numerator is revenue from occupied nights only, so
// numerator and denominator count the same population; legacy keeps lodging / occupied.
func ADRFor(t Totals, basis string) *int64 {
	if basis == CalcStayNight {
		return DivRound(t.OccupiedRevenue, t.Occupied)
	}
	return ADR(t)
}

// RevPAR is lodging revenue per sellable room night.
func RevPAR(t Totals) *int64 { return DivRound(t.Lodging, t.Sellable) }

// Occupancy is occupied / sellable rounded to 4 decimals, nil when nothing was sellable.
func Occupancy(t Totals) *float64 {
	if t.Sellable == 0 {
		return nil
	}
	v := math.Round(float64(t.Occupied)/float64(t.Sellable)*10000) / 10000
	return &v
}
