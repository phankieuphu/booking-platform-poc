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

func TestParseRangeCompatibility(t *testing.T) {
	from := d("2027-03-01")
	to, end := d("2027-03-31"), d("2027-04-01")
	last, with, err := ParseRange(from, &to, nil)
	if err != nil || !last.Equal(to) || with != "to" {
		t.Fatalf("inclusive to: %v %v %v", last, with, err)
	}
	last, with, err = ParseRange(from, nil, &end)
	if err != nil || !last.Equal(to) || with != "end" {
		t.Fatalf("exclusive end must map to the same inclusive last date: %v %v %v", last, with, err)
	}
	if _, _, err := ParseRange(from, &to, &end); err == nil {
		t.Fatal("to and end together must be rejected")
	}
	if _, _, err := ParseRange(from, nil, nil); err == nil {
		t.Fatal("a range end is required")
	}
	if _, _, err := ParseRange(from, nil, &from); err == nil {
		t.Fatal("an empty half-open range must be rejected")
	}
	far := from.AddDate(0, 0, 367)
	if _, _, err := ParseRange(from, nil, &far); err == nil {
		t.Fatal("ranges over 366 days must be rejected")
	}
	ok := from.AddDate(0, 0, 366)
	if _, _, err := ParseRange(from, nil, &ok); err != nil {
		t.Fatalf("366 days must be accepted: %v", err)
	}
}

// R-1 (docs/policies/operating-policies.md): an advance posting inflates legacy ADR; the stay-night
// basis divides occupied revenue by occupied nights.
func TestADRBasisUsesSamePopulation(t *testing.T) {
	tot := Totals{Occupied: 1, Sellable: 10, Lodging: 20000, OccupiedRevenue: 10000, UnoccupiedRevenue: 10000}
	if v := ADRFor(tot, CalcLegacy); v == nil || *v != 20000 {
		t.Fatalf("legacy ADR = %v, want 20000", v)
	}
	if v := ADRFor(tot, CalcStayNight); v == nil || *v != 10000 {
		t.Fatalf("stay-night ADR = %v, want 10000", v)
	}
	if v := ADRFor(Totals{OccupiedRevenue: 500}, CalcStayNight); v != nil {
		t.Fatal("ADR must be null with no occupied nights")
	}
	if c := Describe(CalcStayNight, d("2027-03-01"), d("2027-03-31"), "end", "2027-03-31"); c.Status != "preview_pending_signoff" || c.Range.EndExclusive != "2027-04-01" {
		t.Fatalf("unexpected calculation metadata %+v", c)
	}
	if c := Describe(CalcLegacy, d("2027-03-01"), d("2027-03-31"), "to", "2027-03-31"); c.Version != "legacy-v1" || c.DateBasis != "posting_business_date" {
		t.Fatalf("unexpected legacy metadata %+v", c)
	}
}
