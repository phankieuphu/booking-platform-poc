package policy

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

func exclusive(bps int64) TaxRule {
	return TaxRule{Mode: TaxExclusive, RateBps: bps, Rounding: RoundingPerNight}
}
func inclusive(bps int64) TaxRule {
	return TaxRule{Mode: TaxInclusive, RateBps: bps, Rounding: RoundingPerNight}
}

func TestApplyTaxExclusiveRoundsHalfAwayFromZeroPerNight(t *testing.T) {
	cases := []struct{ rate, disc, bps, wantTax int64 }{
		{10000, 0, 1000, 1000}, {9999, 0, 825, 825}, {10000, 1250, 825, 722}, {1, 0, 5000, 1}, {0, 0, 1000, 0}, {10000, 10000, 1000, 0},
	}
	for _, c := range cases {
		got := ApplyTax(c.rate, c.disc, exclusive(c.bps))
		if got.TaxMinor != c.wantTax || got.RateMinor != c.rate || got.ListRateMinor != c.rate || got.Mode != TaxExclusive {
			t.Errorf("ApplyTax(%d, %d, %d) = %+v, want tax %d", c.rate, c.disc, c.bps, got, c.wantTax)
		}
	}
}

// T-1: an inclusive price of 10,000 at 10% contains 909 tax; the posted room charge is 9,091.
func TestApplyTaxInclusiveExtractsTaxAndKeepsGuestPrice(t *testing.T) {
	got := ApplyTax(10000, 0, inclusive(1000))
	if got.TaxMinor != 909 || got.RateMinor != 9091 || got.ListRateMinor != 10000 {
		t.Fatalf("T-1: got %+v", got)
	}
	for _, c := range []struct{ rate, disc, bps int64 }{{10000, 0, 1000}, {12345, 345, 825}, {1, 0, 10000}, {999, 999, 2000}, {7, 3, 1}} {
		n := ApplyTax(c.rate, c.disc, inclusive(c.bps))
		if n.RateMinor-c.disc+n.TaxMinor != c.rate-c.disc {
			t.Errorf("guest price changed for %+v: %+v", c, n)
		}
		if n.TaxMinor < 0 || n.RateMinor-c.disc < 0 {
			t.Errorf("negative component for %+v: %+v", c, n)
		}
	}
	// Per-night rounding: three nights sum the per-night amounts (no aggregate re-rounding).
	var sum int64
	for range 3 {
		sum += ApplyTax(10000, 0, inclusive(1000)).TaxMinor
	}
	if sum != 3*909 {
		t.Fatalf("aggregate tax %d", sum)
	}
}

func TestFormatInvoiceNumberContinuesSequence(t *testing.T) {
	legacy := LegacyRules(&auth.Property{})
	if got := FormatInvoiceNumber(legacy.Invoice, 1); got != "INV-000001" {
		t.Fatalf("legacy numbering: %s", got)
	}
	// I-1: the sequence continues across a numbering change.
	if got := FormatInvoiceNumber(InvoiceRule{Prefix: "HBR-", MinDigits: 5}, 42); got != "HBR-00042" {
		t.Fatalf("I-1: %s", got)
	}
	if got := FormatInvoiceNumber(InvoiceRule{Prefix: "A", MinDigits: 2}, 1234); got != "A1234" {
		t.Fatalf("minDigits is a minimum: %s", got)
	}
}

func fieldCodes(t *testing.T, err error) map[string]string {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) {
		t.Fatalf("expected validation error, got %v", err)
	}
	out := map[string]string{}
	for _, f := range e.Fields {
		out[f.Field] = f.Code
	}
	return out
}

func TestRulesValidation(t *testing.T) {
	ok := LegacyRules(&auth.Property{TaxRateBps: 1000, NoShowCutoff: 23 * time.Hour})
	if err := ok.Validate(); err != nil {
		t.Fatalf("legacy rules must be valid: %v", err)
	}
	bad := ok
	bad.Tax = TaxRule{Mode: "compound", RateBps: 10001, Rounding: "bankers"}
	bad.Cancellation = CancellationRule{Cutoff: &Cutoff{DaysBeforeArrival: -1, LocalTime: "25:00"},
		FeeBeforeCutoff: Fee{Kind: FeePercentRoom}, FeeAfterCutoff: Fee{Kind: FeeFixed, AmountMinor: ptr(int64(0))}}
	bad.NoShow = NoShowRule{EarliestLocalTime: "9pm", Fee: Fee{Kind: FeeFirstNight, Bps: ptr(int64(10))}}
	bad.Invoice = InvoiceRule{Prefix: "inv ", MinDigits: 0}
	codes := fieldCodes(t, bad.Validate())
	for field, code := range map[string]string{
		"rules.tax.mode": "oneof", "rules.tax.rateBps": "range", "rules.tax.rounding": "oneof",
		"rules.cancellation.cutoff.daysBeforeArrival": "range", "rules.cancellation.cutoff.localTime": "time",
		"rules.cancellation.feeBeforeCutoff.bps": "range", "rules.cancellation.feeAfterCutoff.amountMinor": "range",
		"rules.noShow.earliestLocalTime": "time", "rules.noShow.fee": "unexpected",
		"rules.invoice.prefix": "pattern", "rules.invoice.minDigits": "range",
	} {
		if codes[field] != code {
			t.Errorf("%s: got %q want %q (all: %v)", field, codes[field], code, codes)
		}
	}
	if _, err := ParseRules(json.RawMessage(`{"tax":{"mode":"exclusive","rateBps":0,"rounding":"per_night_half_away_from_zero","exempt":true}}`)); err == nil {
		t.Fatal("unknown rule fields must be rejected")
	}
}

func ptr[T any](v T) *T { return &v }
