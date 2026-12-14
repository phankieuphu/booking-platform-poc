package reporting

import (
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func fmtB(bs []Bucket) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Start.Format(time.DateOnly)+".."+b.End.Format(time.DateOnly))
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestBucketsDaily(t *testing.T) {
	eq(t, fmtB(Buckets(d("2026-02-27"), d("2026-03-01"), Daily)),
		[]string{"2026-02-27..2026-02-27", "2026-02-28..2026-02-28", "2026-03-01..2026-03-01"})
}

func TestBucketsWeeklyISOAndClipped(t *testing.T) {
	// 2026-03-04 is a Wednesday; ISO weeks start Monday 2026-03-09 and 2026-03-16.
	eq(t, fmtB(Buckets(d("2026-03-04"), d("2026-03-17"), Weekly)),
		[]string{"2026-03-04..2026-03-08", "2026-03-09..2026-03-15", "2026-03-16..2026-03-17"})
	// A range starting on Sunday ends its first bucket the same day.
	eq(t, fmtB(Buckets(d("2026-03-08"), d("2026-03-09"), Weekly)),
		[]string{"2026-03-08..2026-03-08", "2026-03-09..2026-03-09"})
	// ISO week spanning a year boundary: 2025-12-29 (Mon) .. 2026-01-04 (Sun).
	eq(t, fmtB(Buckets(d("2025-12-31"), d("2026-01-05"), Weekly)),
		[]string{"2025-12-31..2026-01-04", "2026-01-05..2026-01-05"})
}

func TestBucketsMonthlyClipped(t *testing.T) {
	eq(t, fmtB(Buckets(d("2026-01-15"), d("2026-03-10"), Monthly)),
		[]string{"2026-01-15..2026-01-31", "2026-02-01..2026-02-28", "2026-03-01..2026-03-10"})
	eq(t, fmtB(Buckets(d("2028-02-01"), d("2028-02-29"), Monthly)), []string{"2028-02-01..2028-02-29"})
}

func TestAggregateSumsNumeratorsAndDenominators(t *testing.T) {
	days := []Day{
		{Date: d("2026-03-08"), Occupied: 1, Sellable: 4, Lodging: 10000},
		{Date: d("2026-03-09"), Occupied: 3, Sellable: 4, Lodging: 20000},
		{Date: d("2026-03-10"), Occupied: 0, Sellable: 2, OutOfService: 2},
	}
	got := Aggregate(days, Buckets(d("2026-03-08"), d("2026-03-10"), Weekly))
	if len(got) != 2 || got[0].Occupied != 1 || got[1].Occupied != 3 || got[1].Sellable != 6 || got[1].OutOfService != 2 {
		t.Fatalf("unexpected aggregation: %+v", got)
	}
	// ADR from summed values, not the average of daily ADRs.
	if a := ADR(got[1]); a == nil || *a != 6667 {
		t.Fatalf("ADR = %v", a)
	}
	if r := RevPAR(got[1]); r == nil || *r != 3333 {
		t.Fatalf("RevPAR = %v", r)
	}
}

func TestDivRoundHalfAwayFromZero(t *testing.T) {
	cases := []struct{ n, d, want int64 }{
		{5, 2, 3}, {-5, 2, -3}, {7, 2, 4}, {4, 3, 1}, {5, 3, 2}, {10, 4, 3}, {-10, 4, -3}, {0, 7, 0}, {9, -2, -5},
	}
	for _, c := range cases {
		if got := DivRound(c.n, c.d); got == nil || *got != c.want {
			t.Errorf("DivRound(%d,%d) = %v want %d", c.n, c.d, got, c.want)
		}
	}
	if DivRound(100, 0) != nil {
		t.Fatal("zero denominator must be nil")
	}
}

func TestZeroDenominators(t *testing.T) {
	empty := Totals{Lodging: 500}
	if ADR(empty) != nil || RevPAR(empty) != nil || Occupancy(empty) != nil {
		t.Fatal("metrics with zero denominators must be nil")
	}
	o := Occupancy(Totals{Occupied: 2, Sellable: 3})
	if o == nil || *o != 0.6667 {
		t.Fatalf("occupancy = %v", o)
	}
}
