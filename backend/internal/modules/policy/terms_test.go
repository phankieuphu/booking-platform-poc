package policy

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

var ny, _ = time.LoadLocation("America/New_York")

// Worked-example booking: 2 rooms x 3 nights at 10,000 with 10% exclusive tax.
var example = StayAmounts{FirstNightMinor: 2 * (10000 + 1000), RoomNetMinor: 60000}

func proposedCancellation() CancellationRule {
	return CancellationRule{Cutoff: &Cutoff{DaysBeforeArrival: 1, LocalTime: "18:00"},
		FeeBeforeCutoff: Fee{Kind: FeeNone}, FeeAfterCutoff: Fee{Kind: FeeFirstNight}}
}

// C-3: the cutoff is built in the property's zone, across the 2027-03-14 DST start in New York.
func TestCancellationCutoffHonoursDST(t *testing.T) {
	at := CancellationCutoffAt(&Cutoff{DaysBeforeArrival: 1, LocalTime: "18:00"}, dates.MustParse("2027-03-15"), ny)
	if want := time.Date(2027, 3, 14, 22, 0, 0, 0, time.UTC); !at.Equal(want) {
		t.Fatalf("cutoff %v, want %v (18:00 EDT)", at, want)
	}
	// The day before the change is still EST (UTC-5).
	at = CancellationCutoffAt(&Cutoff{DaysBeforeArrival: 2, LocalTime: "18:00"}, dates.MustParse("2027-03-15"), ny)
	if want := time.Date(2027, 3, 13, 23, 0, 0, 0, time.UTC); !at.Equal(want) {
		t.Fatalf("cutoff %v, want %v (18:00 EST)", at, want)
	}
	// Fall back: 2027-11-07 01:30 occurs twice; Go picks the first (EDT) occurrence deterministically.
	at = CancellationCutoffAt(&Cutoff{DaysBeforeArrival: 0, LocalTime: "01:30"}, dates.MustParse("2027-11-07"), ny)
	if want := time.Date(2027, 11, 7, 5, 30, 0, 0, time.UTC); !at.Equal(want) {
		t.Fatalf("ambiguous local time resolved to %v, want %v", at, want)
	}
	if CancellationCutoffAt(nil, dates.MustParse("2027-03-15"), ny) != nil {
		t.Fatal("no cutoff configured")
	}
}

// C-1 / C-2: the cutoff instant is inclusive (it counts as after the cutoff).
func TestCancellationFeeBoundaries(t *testing.T) {
	arrival := dates.MustParse("2027-03-15")
	before := CancellationFee(proposedCancellation(), arrival, time.Date(2027, 3, 14, 21, 59, 59, 0, time.UTC), ny, example, false)
	if before.ComputedMinor != 0 || before.Method != MethodNone || before.BeforeCutoff == nil || !*before.BeforeCutoff {
		t.Fatalf("C-1: %+v", before)
	}
	after := CancellationFee(proposedCancellation(), arrival, time.Date(2027, 3, 14, 22, 0, 0, 0, time.UTC), ny, example, false)
	if after.ComputedMinor != 22000 || after.Method != MethodRetained || *after.BeforeCutoff {
		t.Fatalf("C-2: %+v", after)
	}
	overridden := CancellationFee(proposedCancellation(), arrival, time.Date(2027, 3, 14, 22, 0, 0, 0, time.UTC), ny, example, true)
	if overridden.ComputedMinor != 0 {
		t.Fatalf("ignoreCutoff must apply the before-cutoff fee: %+v", overridden)
	}
	legacy := LegacyRules(&auth.Property{NoShowCutoff: 23 * time.Hour})
	if q := CancellationFee(legacy.Cancellation, arrival, time.Date(2027, 3, 15, 23, 0, 0, 0, time.UTC), ny, example, false); q.ComputedMinor != 0 || q.CutoffAt != nil {
		t.Fatalf("legacy cancellation never charges: %+v", q)
	}
}

func TestFeeKinds(t *testing.T) {
	bps, fixed := int64(2500), int64(5000)
	for _, c := range []struct {
		fee    Fee
		method string
		amount int64
	}{
		{Fee{Kind: FeeNone}, MethodNone, 0},
		{Fee{Kind: FeeFirstNight}, MethodRetained, 22000},
		{Fee{Kind: FeePercentRoom, Bps: &bps}, MethodCharge, 15000},
		{Fee{Kind: FeeFixed, AmountMinor: &fixed}, MethodCharge, 5000},
	} {
		m, a := FeeAmount(c.fee, example)
		if m != c.method || a != c.amount {
			t.Errorf("%s: got %s %d, want %s %d", c.fee.Kind, m, a, c.method, c.amount)
		}
	}
}

// N-1: legacy no-show retains the first night from 23:00 local on the arrival date.
func TestNoShowRule(t *testing.T) {
	legacy := LegacyRules(&auth.Property{NoShowCutoff: 23 * time.Hour})
	q := NoShowFee(legacy.NoShow, dates.MustParse("2027-03-15"), ny, example)
	if want := time.Date(2027, 3, 16, 3, 0, 0, 0, time.UTC); !q.CutoffAt.Equal(want) {
		t.Fatalf("no-show from %v, want %v", q.CutoffAt, want)
	}
	if q.Method != MethodRetained || q.ComputedMinor != 22000 {
		t.Fatalf("N-1 fee: %+v", q)
	}
}

func status(err error) (int, string) {
	var e *httpx.Error
	if errors.As(err, &e) {
		code := e.Code
		if len(e.Fields) > 0 {
			code = e.Fields[0].Code
		}
		return e.Status, code
	}
	return 0, ""
}

func TestDecideOverridePermissionsAndLimits(t *testing.T) {
	retained := FeeQuote{Method: MethodRetained, ComputedMinor: 22000}
	charge := FeeQuote{Method: MethodCharge, ComputedMinor: 15000}
	zero, partial, over := int64(0), int64(1000), int64(15001)

	if d, err := DecideOverride(charge, nil, false, false); err != nil || d.AppliedMinor != 15000 || d.FeeOverridden {
		t.Fatalf("no override: %+v %v", d, err)
	}
	cases := []struct {
		name          string
		q             FeeQuote
		o             Override
		can, cutoff   bool
		wantStatus    int
		wantCode      string
		wantApplied   int64
		feeOverridden bool
	}{
		{"receptionist without permission", charge, Override{FeeAmountMinor: &zero, Reason: "goodwill"}, false, false, http.StatusForbidden, httpx.CodeForbidden, 0, false},
		{"waive charge", charge, Override{FeeAmountMinor: &zero, Reason: "goodwill"}, true, false, 0, "", 0, true},
		{"reduce charge", charge, Override{FeeAmountMinor: &partial, Reason: "goodwill"}, true, false, 0, "", 1000, true},
		{"cannot increase", charge, Override{FeeAmountMinor: &over, Reason: "x"}, true, false, http.StatusUnprocessableEntity, CodeOverrideExceeds, 0, false},
		{"retained night partial", retained, Override{FeeAmountMinor: &partial, Reason: "x"}, true, false, http.StatusUnprocessableEntity, CodeOverridePartial, 0, false},
		{"retained night waived", retained, Override{FeeAmountMinor: &zero, Reason: "flight cancelled"}, true, false, 0, "", 0, true},
		{"empty override", charge, Override{Reason: "x"}, true, false, http.StatusUnprocessableEntity, CodeOverrideEmpty, 0, false},
		{"cutoff not applicable", charge, Override{IgnoreCutoff: true, Reason: "x"}, true, false, http.StatusUnprocessableEntity, CodeOverrideNotUsed, 0, false},
		{"cutoff override", charge, Override{IgnoreCutoff: true, Reason: "late arrival"}, true, true, 0, "", 15000, false},
	}
	for _, c := range cases {
		o := c.o
		d, err := DecideOverride(c.q, &o, c.can, c.cutoff)
		st, code := status(err)
		if st != c.wantStatus || code != c.wantCode {
			t.Errorf("%s: got %d %s (%v), want %d %s", c.name, st, code, err, c.wantStatus, c.wantCode)
			continue
		}
		if err == nil && (d.AppliedMinor != c.wantApplied || d.FeeOverridden != c.feeOverridden) {
			t.Errorf("%s: got %+v", c.name, d)
		}
	}
}

func TestTermsForStay(t *testing.T) {
	no := 3
	v := &Version{VersionNo: &no, Rules: Rules{Tax: exclusive(1000), Cancellation: proposedCancellation(),
		NoShow: NoShowRule{EarliestLocalTime: "23:00", Fee: Fee{Kind: FeeFirstNight}}, Invoice: InvoiceRule{Prefix: "INV-", MinDigits: 6}}}
	st := TermsFor(v, "America/New_York").ForStay(dates.MustParse("2027-03-15"), ny)
	if st.VersionNo != 3 || st.FreeCancellationUntil == nil || !st.FreeCancellationUntil.Equal(time.Date(2027, 3, 14, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected stay terms %+v", st)
	}
}

func TestEffectiveInstant(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	at, err := EffectiveInstant(nil, nil, ny, now)
	if err != nil || !at.Equal(now) {
		t.Fatalf("default is now: %v %v", at, err)
	}
	d := "2027-03-15"
	at, err = EffectiveInstant(nil, &d, ny, now)
	if err != nil || !at.Equal(time.Date(2027, 3, 15, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("local midnight after DST start is 04:00 UTC: %v %v", at, err)
	}
	past := now.Add(-time.Minute)
	if _, err := EffectiveInstant(&past, nil, ny, now); err == nil {
		t.Fatal("past effective instant must be rejected")
	}
	if _, err := EffectiveInstant(&now, &d, ny, now); err == nil {
		t.Fatal("effectiveFrom and effectiveDate are exclusive")
	}
}
