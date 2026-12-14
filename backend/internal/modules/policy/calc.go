package policy

import (
	"fmt"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// ---- Tax ----

// NightTax is the explained tax result for one night of one room.
type NightTax struct {
	ListRateMinor int64 // the configured (seasonal) nightly price
	RateMinor     int64 // the tax-exclusive room charge posted to the folio
	TaxMinor      int64
	RateBps       int64
	Mode          string
}

// ApplyTax computes one night's tax in integer minor units, rounding half away from zero per night.
//
// Exclusive: the room charge is the list rate and tax = (list - discount) * bps / 10000.
// Inclusive: the guest pays list - discount; tax is extracted from that gross amount as
// gross - round(gross * 10000 / (10000 + bps)), and the posted room charge is list - tax, so that
// room charge - discount + tax always equals the price the guest saw.
func ApplyTax(listRate, discount int64, t TaxRule) NightTax {
	out := NightTax{ListRateMinor: listRate, RateMinor: listRate, RateBps: t.RateBps, Mode: t.Mode}
	if out.Mode == "" {
		out.Mode = TaxExclusive
	}
	if out.Mode == TaxInclusive {
		gross := listRate - discount
		net := divRound(gross*10000, 10000+t.RateBps)
		out.TaxMinor = gross - net
		out.RateMinor = listRate - out.TaxMinor
		return out
	}
	out.TaxMinor = money.ApplyBps(listRate-discount, t.RateBps)
	return out
}

// divRound divides rounding half away from zero (den > 0).
func divRound(num, den int64) int64 {
	if num >= 0 {
		return (2*num + den) / (2 * den)
	}
	return -((-2*num + den) / (2 * den))
}

// TaxLine is one rate group of a tax breakdown.
type TaxLine struct {
	Mode         *string     `json:"mode"`
	RateBps      *int64      `json:"rateBps"`
	Taxable      money.Money `json:"taxable"`
	Tax          money.Money `json:"tax"`
	Unattributed bool        `json:"unattributed"`
}

// ---- Cutoffs ----

// CancellationCutoffAt is the UTC instant of the cutoff for a stay arriving on arrival (a civil
// date). The wall clock is built in the property's IANA zone, so DST transitions are honoured.
func CancellationCutoffAt(c *Cutoff, arrival time.Time, loc *time.Location) *time.Time {
	if c == nil {
		return nil
	}
	clock, err := dates.ParseClock(c.LocalTime)
	if err != nil {
		return nil
	}
	at := dates.LocalInstant(arrival.AddDate(0, 0, -c.DaysBeforeArrival), clock, loc)
	return &at
}

// NoShowFrom is the first instant a no-show may be recorded for an arrival date.
func NoShowFrom(r NoShowRule, arrival time.Time, loc *time.Location) time.Time {
	clock, err := dates.ParseClock(r.EarliestLocalTime)
	if err != nil {
		clock = 23 * time.Hour
	}
	return dates.LocalInstant(arrival, clock, loc)
}

// ---- Fees ----

// Fee methods: how an applied fee reaches the folio.
const (
	MethodNone     = "none"
	MethodRetained = "retained_nights" // the first night's room and tax charges are not credited
	MethodCharge   = "fee_charge"      // all nights are credited and a separate fee charge is posted
)

// StayAmounts are the reservation amounts a fee is computed from.
type StayAmounts struct {
	FirstNightMinor int64 // uncredited room + tax charges of the arrival night, all room lines
	RoomNetMinor    int64 // room charges net of discounts (excluding tax), current snapshot
}

// FeeQuote is the outcome of applying a fee rule.
type FeeQuote struct {
	Rule          Fee
	Method        string
	ComputedMinor int64
	CutoffAt      *time.Time
	BeforeCutoff  *bool
}

// FeeAmount applies one fee rule to the stay amounts.
func FeeAmount(f Fee, a StayAmounts) (method string, amount int64) {
	switch f.Kind {
	case FeeFirstNight:
		return MethodRetained, max(a.FirstNightMinor, 0)
	case FeePercentRoom:
		if f.Bps == nil {
			return MethodNone, 0
		}
		return MethodCharge, max(money.ApplyBps(a.RoomNetMinor, *f.Bps), 0)
	case FeeFixed:
		if f.AmountMinor == nil {
			return MethodNone, 0
		}
		return MethodCharge, *f.AmountMinor
	}
	return MethodNone, 0
}

// CancellationFee selects the before- or after-cutoff fee at instant now. The cutoff instant itself
// counts as after the cutoff. ignoreCutoff (an authorised override) always uses the before-cutoff fee.
func CancellationFee(r CancellationRule, arrival, now time.Time, loc *time.Location, a StayAmounts, ignoreCutoff bool) FeeQuote {
	q := FeeQuote{Rule: r.FeeBeforeCutoff, CutoffAt: CancellationCutoffAt(r.Cutoff, arrival, loc)}
	if q.CutoffAt != nil {
		before := now.Before(*q.CutoffAt)
		q.BeforeCutoff = &before
		if !before && !ignoreCutoff {
			q.Rule = r.FeeAfterCutoff
		}
	}
	q.Method, q.ComputedMinor = FeeAmount(q.Rule, a)
	if q.ComputedMinor == 0 {
		q.Method = MethodNone
	}
	return q
}

// NoShowFee applies the no-show fee rule.
func NoShowFee(r NoShowRule, arrival time.Time, loc *time.Location, a StayAmounts) FeeQuote {
	from := NoShowFrom(r, arrival, loc)
	q := FeeQuote{Rule: r.Fee, CutoffAt: &from}
	q.Method, q.ComputedMinor = FeeAmount(r.Fee, a)
	if q.ComputedMinor == 0 {
		q.Method = MethodNone
	}
	return q
}

// ---- Invoice numbering ----

// FormatInvoiceNumber renders a per-property sequence value with the numbering rule.
func FormatInvoiceNumber(r InvoiceRule, seq int64) string {
	digits := r.MinDigits
	if digits < 1 {
		digits = 6
	}
	return fmt.Sprintf("%s%0*d", r.Prefix, digits, seq)
}
