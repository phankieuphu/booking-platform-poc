package reporting

import (
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Calculation bases. legacy is the approved POC baseline (ADR 0007) and the default; stay_night is a
// preview for the operator review (docs/policies/operating-policies.md, example R-1) and is labelled
// as pending sign-off in every response until finance approves it.
const (
	CalcLegacy    = "legacy"
	CalcStayNight = "stay_night"
)

// Calculation describes how a report's figures were derived. It is published with every response so
// historical comparisons across calculation versions are visible rather than silent.
type Calculation struct {
	Basis       string            `json:"basis"`
	Version     string            `json:"version"`
	Status      string            `json:"status"`
	DateBasis   string            `json:"dateBasis"`
	Range       RangeView         `json:"range"`
	Definitions map[string]string `json:"definitions"`
}

// RangeView states the requested business-date range in both conventions.
type RangeView struct {
	From          string `json:"from"`
	ToInclusive   string `json:"toInclusive"`
	EndExclusive  string `json:"endExclusive"`
	RequestedWith string `json:"requestedWith"`
}

// ParseRange accepts the dashboard's legacy inclusive `to` or the half-open `end` (exactly one) and
// returns the inclusive last business date. This is the documented compatibility path: new clients
// send `end`; `to` keeps working with its original inclusive meaning.
func ParseRange(from time.Time, to, end *time.Time) (last time.Time, requestedWith string, err error) {
	switch {
	case to != nil && end != nil:
		return time.Time{}, "", httpx.Invalid(httpx.Field("end", "exclusive", "use either end (exclusive) or to (inclusive), not both"))
	case to == nil && end == nil:
		return time.Time{}, "", httpx.Invalid(httpx.Field("end", "required", "end (exclusive) or to (inclusive) is required"))
	case end != nil:
		if !end.After(from) {
			return time.Time{}, "", httpx.Invalid(httpx.Field("end", "range", "must be after from"))
		}
		last, requestedWith = end.AddDate(0, 0, -1), "end"
	default:
		if to.Before(from) {
			return time.Time{}, "", httpx.Invalid(httpx.Field("to", "range", "must be on or after from"))
		}
		last, requestedWith = *to, "to"
	}
	if int(last.Sub(from).Hours()/24+0.5)+1 > MaxReportDays {
		return time.Time{}, "", httpx.Invalid(httpx.Field(requestedWith, "range", "reports are limited to 366 days"))
	}
	return last, requestedWith, nil
}

// Describe returns the calculation metadata for a basis and range.
func Describe(basis string, from, last time.Time, requestedWith, today string) Calculation {
	r := RangeView{From: from.Format(time.DateOnly), ToInclusive: last.Format(time.DateOnly),
		EndExclusive: last.AddDate(0, 0, 1).Format(time.DateOnly), RequestedWith: requestedWith}
	common := map[string]string{
		"occupiedRoomNights":     "Nights covered by in-house or completed room allocations (guests who checked in). Confirmed-not-arrived, no-show, cancelled, and released allocations are excluded.",
		"sellableRoomNights":     "Active rooms minus rooms under a maintenance or out-of-service block that night.",
		"occupancyRate":          "occupiedRoomNights / sellableRoomNights, 4 decimals; null when nothing was sellable.",
		"feesTaxPaymentsRefunds": "By posting business date (all bases).",
	}
	if basis == CalcStayNight {
		common["realizedNights"] = "Only nights before the property's current business date (" + today + ") are realized; later nights contribute nothing to room nights or revenue on this basis."
		common["occupiedRoomNights"] += " Realized nights only."
		common["sellableRoomNights"] += " Realized nights only."
		common["lodgingRevenue"] = "Room charges net of the credits applied to them (discounts, cancellations, no-show, early departure, repricing), attributed to the stay night of the charge, for nights before the property's current business date (" + today + "). Manual room charges without a stay night use their posting business date."
		common["occupiedRoomRevenue"] = "The part of lodgingRevenue on nights the same room line was occupied (in-house or completed)."
		common["unoccupiedRoomRevenue"] = "The part of lodgingRevenue on past nights without an occupied allocation for that room line: retained no-show or cancellation nights and arrivals not yet resolved. Whether it belongs in lodging revenue is pending sign-off."
		common["adr"] = "occupiedRoomRevenue / occupiedRoomNights (same population in numerator and denominator), rounded half away from zero; null when the denominator is 0."
		common["revpar"] = "lodgingRevenue / sellableRoomNights, rounded half away from zero; null when the denominator is 0."
		return Calculation{Basis: basis, Version: "stay-night-v1-preview", Status: "preview_pending_signoff", DateBasis: "stay_night", Range: r, Definitions: common}
	}
	common["lodgingRevenue"] = "Room charges minus room-category credits (including discounts), by posting business date. Room charges are posted at confirmation with the stay night as business date, so future nights can appear before they are occupied, and credits appear on the day they are posted."
	common["adr"] = "lodgingRevenue / occupiedRoomNights, rounded half away from zero; null when the denominator is 0. Advance postings and credits by posting date can make ADR diverge from occupied revenue (see docs/policies/operating-policies.md, R-1)."
	common["revpar"] = "lodgingRevenue / sellableRoomNights, rounded half away from zero; null when the denominator is 0."
	return Calculation{Basis: CalcLegacy, Version: "legacy-v1", Status: "approved_baseline", DateBasis: "posting_business_date", Range: r, Definitions: common}
}
