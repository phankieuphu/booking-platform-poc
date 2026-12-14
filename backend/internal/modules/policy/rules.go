// Package policy implements configurable, property-scoped operating policies (ADR 0010): versioned
// tax, invoice numbering, cancellation, and no-show rules; their resolution and pinning; and the pure
// calculations (tax, cutoffs, fees) that booking and billing apply. Every property has an immutable
// legacy version that reproduces the POC defaults of ADR 0007 by reading live property settings.
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// Tax modes and the only supported rounding rule.
const (
	TaxExclusive     = "exclusive"
	TaxInclusive     = "inclusive"
	RoundingPerNight = "per_night_half_away_from_zero"
)

// Fee kinds.
const (
	FeeNone        = "none"
	FeeFirstNight  = "first_night"
	FeePercentRoom = "percent_of_room_total"
	FeeFixed       = "fixed"
)

// TaxRule is how tax is calculated on room nights.
type TaxRule struct {
	Mode     string `json:"mode"`
	RateBps  int64  `json:"rateBps"`
	Rounding string `json:"rounding"`
}

// Cutoff is a property-local wall-clock time a number of days before arrival.
type Cutoff struct {
	DaysBeforeArrival int    `json:"daysBeforeArrival"`
	LocalTime         string `json:"localTime"`
}

// Fee is a cancellation or no-show fee rule.
type Fee struct {
	Kind        string `json:"kind"`
	Bps         *int64 `json:"bps,omitempty"`
	AmountMinor *int64 `json:"amountMinor,omitempty"`
}

// CancellationRule charges FeeBeforeCutoff until the cutoff instant (exclusive) and FeeAfterCutoff
// from it. Without a cutoff, FeeBeforeCutoff always applies.
type CancellationRule struct {
	Cutoff          *Cutoff `json:"cutoff"`
	FeeBeforeCutoff Fee     `json:"feeBeforeCutoff"`
	FeeAfterCutoff  Fee     `json:"feeAfterCutoff"`
}

// NoShowRule allows recording a no-show from EarliestLocalTime on the arrival date.
type NoShowRule struct {
	EarliestLocalTime string `json:"earliestLocalTime"`
	Fee               Fee    `json:"fee"`
}

// InvoiceRule formats per-property invoice numbers: Prefix + zero-padded sequence.
type InvoiceRule struct {
	Prefix    string `json:"prefix"`
	MinDigits int    `json:"minDigits"`
}

// Rules is the full rule set of a policy version.
type Rules struct {
	Tax          TaxRule          `json:"tax"`
	Cancellation CancellationRule `json:"cancellation"`
	NoShow       NoShowRule       `json:"noShow"`
	Invoice      InvoiceRule      `json:"invoice"`
}

// LegacyRules reproduces the POC defaults (ADR 0007) from the live property settings: exclusive tax
// at the property rate, no cancellation fee, first night retained on no-show after the property's
// no-show cutoff, and INV-000001 numbering.
func LegacyRules(prop *auth.Property) Rules {
	return Rules{
		Tax:          TaxRule{Mode: TaxExclusive, RateBps: prop.TaxRateBps, Rounding: RoundingPerNight},
		Cancellation: CancellationRule{FeeBeforeCutoff: Fee{Kind: FeeNone}, FeeAfterCutoff: Fee{Kind: FeeNone}},
		NoShow:       NoShowRule{EarliestLocalTime: clockString(prop.NoShowCutoff), Fee: Fee{Kind: FeeFirstNight}},
		Invoice:      InvoiceRule{Prefix: "INV-", MinDigits: 6},
	}
}

func clockString(d time.Duration) string {
	mins := int(d / time.Minute)
	return fmt.Sprintf("%02d:%02d", mins/60, mins%60)
}

var prefixRe = regexp.MustCompile(`^[A-Z0-9][A-Z0-9/-]{0,11}$`)

// ParseRules decodes rules strictly (unknown fields are rejected) and validates them. Field paths in
// errors are prefixed with "rules.".
func ParseRules(raw json.RawMessage) (Rules, error) {
	var r Rules
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, httpx.Invalid(httpx.Field("rules", "invalid", "rules must match the PolicyRules schema: "+err.Error()))
	}
	return r, r.Validate()
}

// Validate checks every rule and reports all invalid fields at once.
func (r Rules) Validate() error {
	var fe []httpx.FieldError
	add := func(field, code, msg string) { fe = append(fe, httpx.Field("rules."+field, code, msg)) }
	switch r.Tax.Mode {
	case TaxExclusive, TaxInclusive:
	default:
		add("tax.mode", "oneof", "must be exclusive or inclusive")
	}
	if r.Tax.RateBps < 0 || r.Tax.RateBps > 10000 {
		add("tax.rateBps", "range", "must be between 0 and 10000 basis points")
	}
	if r.Tax.Rounding != RoundingPerNight {
		add("tax.rounding", "oneof", "must be "+RoundingPerNight+" (other rounding rules are pending a finance decision)")
	}
	if c := r.Cancellation.Cutoff; c != nil {
		if c.DaysBeforeArrival < 0 || c.DaysBeforeArrival > 365 {
			add("cancellation.cutoff.daysBeforeArrival", "range", "must be between 0 and 365")
		}
		if _, err := dates.ParseClock(c.LocalTime); err != nil || len(c.LocalTime) != 5 {
			add("cancellation.cutoff.localTime", "time", "must be a property-local time HH:MM")
		}
	}
	validateFee(r.Cancellation.FeeBeforeCutoff, "cancellation.feeBeforeCutoff", add)
	validateFee(r.Cancellation.FeeAfterCutoff, "cancellation.feeAfterCutoff", add)
	if _, err := dates.ParseClock(r.NoShow.EarliestLocalTime); err != nil || len(r.NoShow.EarliestLocalTime) != 5 {
		add("noShow.earliestLocalTime", "time", "must be a property-local time HH:MM")
	}
	validateFee(r.NoShow.Fee, "noShow.fee", add)
	if !prefixRe.MatchString(r.Invoice.Prefix) {
		add("invoice.prefix", "pattern", "must be 1-12 characters of A-Z, 0-9, '/' or '-', starting with a letter or digit")
	}
	if r.Invoice.MinDigits < 1 || r.Invoice.MinDigits > 12 {
		add("invoice.minDigits", "range", "must be between 1 and 12")
	}
	if len(fe) > 0 {
		return httpx.Invalid(fe...)
	}
	return nil
}

func validateFee(f Fee, field string, add func(field, code, msg string)) {
	switch f.Kind {
	case FeeNone, FeeFirstNight:
		if f.Bps != nil || f.AmountMinor != nil {
			add(field, "unexpected", "bps and amountMinor are not used by fee kind "+f.Kind)
		}
	case FeePercentRoom:
		if f.Bps == nil || *f.Bps < 1 || *f.Bps > 10000 {
			add(field+".bps", "range", "must be between 1 and 10000 basis points")
		}
		if f.AmountMinor != nil {
			add(field+".amountMinor", "unexpected", "not used by fee kind "+f.Kind)
		}
	case FeeFixed:
		if f.AmountMinor == nil || *f.AmountMinor < 1 || *f.AmountMinor > money.MaxMinor {
			add(field+".amountMinor", "range", "must be a positive amount in minor units")
		}
		if f.Bps != nil {
			add(field+".bps", "unexpected", "not used by fee kind "+f.Kind)
		}
	default:
		add(field+".kind", "oneof", "must be one of none, first_night, percent_of_room_total, fixed")
	}
}
