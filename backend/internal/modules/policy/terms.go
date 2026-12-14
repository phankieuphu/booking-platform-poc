package policy

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Terms is the guest-visible snapshot pinned to a reservation (reservations.agreed_terms): the rules
// the guest agreed to, without internal document settings.
type Terms struct {
	PolicyVersionID uuid.UUID        `json:"policyVersionId"`
	VersionNo       int              `json:"versionNo"`
	Legacy          bool             `json:"legacy"`
	Backfilled      bool             `json:"backfilled,omitempty"`
	TimeZone        string           `json:"timeZone"`
	Tax             TaxRule          `json:"tax"`
	Cancellation    CancellationRule `json:"cancellation"`
	NoShow          NoShowRule       `json:"noShow"`
}

// TermsFor snapshots the guest-visible part of a version's effective rules.
func TermsFor(v *Version, timeZone string) Terms {
	no := 0
	if v.VersionNo != nil {
		no = *v.VersionNo
	}
	return Terms{PolicyVersionID: v.ID, VersionNo: no, Legacy: v.Legacy, TimeZone: timeZone, Tax: v.Rules.Tax,
		Cancellation: v.Rules.Cancellation, NoShow: v.Rules.NoShow}
}

// StayTerms is Terms with the instants that apply to one stay (computed from the current arrival).
type StayTerms struct {
	Terms
	// FreeCancellationUntil is the cancellation cutoff instant (UTC); null when the policy has no cutoff.
	FreeCancellationUntil *time.Time `json:"freeCancellationUntil"`
	// NoShowFrom is the first instant (UTC) a no-show may be recorded.
	NoShowFrom time.Time `json:"noShowFrom"`
}

// ForStay computes stay-specific instants for an arrival date in the property's zone.
func (t Terms) ForStay(arrival time.Time, loc *time.Location) StayTerms {
	return StayTerms{Terms: t, FreeCancellationUntil: CancellationCutoffAt(t.Cancellation.Cutoff, arrival, loc),
		NoShowFrom: NoShowFrom(t.NoShow, arrival, loc)}
}

// ---- Overrides ----

// Override is a staff override of a cancellation or no-show assessment.
type Override struct {
	// FeeAmountMinor reduces (or, with 0, waives) the policy fee. It can never exceed the policy amount.
	FeeAmountMinor *int64 `json:"feeAmountMinor" binding:"omitempty,min=0,max=9007199254740991"`
	// IgnoreCutoff applies the before-cutoff fee to a late cancellation, or allows recording a
	// no-show before the policy's earliest time on the arrival date.
	IgnoreCutoff bool   `json:"ignoreCutoff"`
	Reason       string `json:"reason" binding:"required,min=1,max=500"`
}

// OverrideDecision is the validated outcome of applying an optional override to a fee quote.
type OverrideDecision struct {
	AppliedMinor     int64
	FeeOverridden    bool
	CutoffOverridden bool
}

// Field error codes for rejected overrides.
const (
	CodeOverrideExceeds = "exceeds_policy"
	CodeOverridePartial = "retained_night_partial"
	CodeOverrideEmpty   = "empty"
	CodeOverrideNotUsed = "not_applicable"
	PermissionForbidden = "missing permission reservations.policy_override"
)

// DecideOverride validates an override against the caller's permission and the policy quote.
// cutoffApplies reports whether a cutoff could be overridden in this command.
func DecideOverride(q FeeQuote, o *Override, canOverride, cutoffApplies bool) (OverrideDecision, error) {
	d := OverrideDecision{AppliedMinor: q.ComputedMinor}
	if o == nil {
		return d, nil
	}
	if !canOverride {
		return d, httpx.NewError(http.StatusForbidden, httpx.CodeForbidden, PermissionForbidden)
	}
	if o.FeeAmountMinor == nil && !o.IgnoreCutoff {
		return d, httpx.Invalid(httpx.Field("override", CodeOverrideEmpty, "set feeAmountMinor and/or ignoreCutoff"))
	}
	if o.IgnoreCutoff {
		if !cutoffApplies {
			return d, httpx.Invalid(httpx.Field("override.ignoreCutoff", CodeOverrideNotUsed, "no cutoff applies to this action at this time"))
		}
		d.CutoffOverridden = true
	}
	if o.FeeAmountMinor != nil {
		amt := *o.FeeAmountMinor
		if amt > q.ComputedMinor {
			return d, httpx.Invalid(httpx.Field("override.feeAmountMinor", CodeOverrideExceeds,
				fmt.Sprintf("cannot exceed the policy fee of %d minor units", q.ComputedMinor))).With("policyFeeMinor", q.ComputedMinor)
		}
		if q.Method == MethodRetained && amt != 0 && amt != q.ComputedMinor {
			return d, httpx.Invalid(httpx.Field("override.feeAmountMinor", CodeOverridePartial,
				"a retained-night fee can only be kept in full or waived (0)"))
		}
		d.AppliedMinor, d.FeeOverridden = amt, amt != q.ComputedMinor
	}
	return d, nil
}
