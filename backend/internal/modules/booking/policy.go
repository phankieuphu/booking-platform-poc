package booking

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// Policy actions and the fee assessment kinds they record.
const (
	ActionCancel = "cancel"
	ActionNoShow = "no_show"

	// CodeFeeChanged reports that the policy fee differs from the amount the caller confirmed.
	CodeFeeChanged = "POLICY_FEE_CHANGED"
)

func assessmentKind(action string) string {
	if action == ActionNoShow {
		return "no_show"
	}
	return "cancellation"
}

// quoteTaxBreakdown groups a quote's nights by tax mode and rate.
func quoteTaxBreakdown(lines []QuoteLine, currency string) []policy.TaxLine {
	type key struct {
		mode string
		bps  int64
	}
	sums := map[key][2]int64{}
	var order []key
	for _, l := range lines {
		for _, n := range l.Nights {
			k := key{n.TaxMode, n.TaxRateBps}
			if _, ok := sums[k]; !ok {
				order = append(order, k)
			}
			s := sums[k]
			s[0] += n.RateMinor - n.DiscountMinor
			s[1] += n.TaxMinor
			sums[k] = s
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return order[a].bps < order[b].bps })
	out := []policy.TaxLine{}
	for _, k := range order {
		line := policy.TaxLine{Taxable: money.New(sums[k][0], currency), Tax: money.New(sums[k][1], currency)}
		if k.mode == "" {
			line.Unattributed = true
		} else {
			mode, bps := k.mode, k.bps
			line.Mode, line.RateBps = &mode, &bps
		}
		out = append(out, line)
	}
	return out
}

// stayTerms renders pinned terms with the instants for the given arrival.
func stayTerms(t policy.Terms, arrival time.Time) policy.StayTerms {
	loc, err := time.LoadLocation(t.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	return t.ForStay(arrival, loc)
}

// ---- Assessment ----

// resState is the reservation state a policy assessment is evaluated against.
type resState struct {
	ID              uuid.UUID
	Status          string
	Arrival         time.Time
	Departure       time.Time
	FolioID         uuid.UUID
	PolicyVersionID uuid.UUID
}

// evaluation is the policy outcome of a cancellation or no-show at one instant.
type evaluation struct {
	Version    *policy.Version
	Quote      policy.FeeQuote
	Amounts    policy.StayAmounts
	Blocked    error // the action is not allowed now (state or time rule)
	TimeOnly   bool  // Blocked only by the no-show earliest time, which an override may lift
	CreditFrom time.Time
}

// evaluate applies the reservation's pinned policy to an action at instant now.
func evaluate(ctx context.Context, tx pgx.Tx, prop *auth.Property, r resState, action string, now time.Time, ignoreCutoff bool) (*evaluation, error) {
	v, err := policy.PinnedRules(ctx, tx, prop, r.PolicyVersionID)
	if err != nil {
		return nil, err
	}
	ev := &evaluation{Version: v}
	nextNight := r.Arrival.AddDate(0, 0, 1)
	if ev.Amounts.FirstNightMinor, err = billing.UncreditedNightCharges(ctx, tx, r.FolioID, r.Arrival, &nextNight); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `SELECT room_total_minor - discount_total_minor FROM reservations WHERE id = $1`, r.ID).Scan(&ev.Amounts.RoomNetMinor); err != nil {
		return nil, err
	}
	switch action {
	case ActionCancel:
		ev.Blocked = CheckCancel(r.Status)
		ev.Quote = policy.CancellationFee(v.Rules.Cancellation, r.Arrival, now, prop.Location, ev.Amounts, ignoreCutoff)
	case ActionNoShow:
		cutoff, _ := dates.ParseClock(v.Rules.NoShow.EarliestLocalTime)
		ev.Blocked = CheckNoShow(r.Status, r.Arrival, now, prop.Location, cutoff)
		if ev.Blocked != nil && r.Status == StatusConfirmed && !prop.BusinessDate(now).Before(r.Arrival) {
			ev.TimeOnly = true
		}
		ev.Quote = policy.NoShowFee(v.Rules.NoShow, r.Arrival, prop.Location, ev.Amounts)
	}
	ev.CreditFrom = r.Arrival
	if ev.Quote.Method == policy.MethodRetained && ev.Quote.ComputedMinor > 0 {
		ev.CreditFrom = nextNight
	}
	return ev, nil
}

// cutoffOverridable reports whether ignoreCutoff would change this evaluation.
func (ev *evaluation) cutoffOverridable(action string) bool {
	if action == ActionNoShow {
		return ev.TimeOnly
	}
	return ev.Quote.BeforeCutoff != nil && !*ev.Quote.BeforeCutoff
}

// policyCommandInput is the body of cancel and no-show commands.
type policyCommandInput struct {
	Reason string `json:"reason" binding:"required,min=1,max=500"`
	// ExpectedFeeMinor is the policy fee the caller showed the user; a different current fee (for
	// example because the cutoff passed meanwhile) returns 409 POLICY_FEE_CHANGED.
	ExpectedFeeMinor *int64           `json:"expectedFeeMinor" binding:"omitempty,min=0"`
	Override         *policy.Override `json:"override"`
}

// settlePolicyCommand runs the policy part of a cancellation or no-show inside the command
// transaction: it evaluates the pinned policy, validates any override, credits nights, posts a fee
// charge when the policy requires one, and records the assessment exactly once.
func settlePolicyCommand(ctx context.Context, x *cmdCtx, action string, in policyCommandInput, meta map[string]any) error {
	ignore := in.Override != nil && in.Override.IgnoreCutoff
	if in.Override != nil && !x.p.Can(auth.PermPolicyOverride) {
		return httpx.Forbidden(policy.PermissionForbidden)
	}
	ev, err := evaluate(ctx, x.tx, x.prop, x.state(), action, x.now, ignore)
	if err != nil {
		return err
	}
	if ev.Blocked != nil && !(action == ActionNoShow && ignore && ev.TimeOnly) {
		return ev.Blocked
	}
	if in.ExpectedFeeMinor != nil && *in.ExpectedFeeMinor != ev.Quote.ComputedMinor {
		return httpx.Conflict(CodeFeeChanged, "the policy fee changed since it was shown; review the new amount and retry").
			With("currentFeeMinor", ev.Quote.ComputedMinor)
	}
	dec, err := policy.DecideOverride(ev.Quote, in.Override, x.p.Can(auth.PermPolicyOverride), ev.cutoffOverridable(action))
	if err != nil {
		return err
	}
	if ev.Quote.Method == policy.MethodRetained && dec.AppliedMinor == 0 {
		ev.CreditFrom = x.arrival
	}
	kind := assessmentKind(action)
	if _, err := billing.CreditNights(ctx, x.tx, x.folioID, ev.CreditFrom, nil, kind, x.today, &x.p.IdentityID); err != nil {
		return err
	}
	var feeEntry *uuid.UUID
	if ev.Quote.Method == policy.MethodCharge && dec.AppliedMinor > 0 {
		label := "Cancellation fee"
		if action == ActionNoShow {
			label = "No-show fee"
		}
		id, err := billing.Post(ctx, x.tx, billing.Entry{TenantID: x.p.TenantID, PropertyID: x.prop.ID, FolioID: x.folioID, Type: billing.EntryCharge,
			Category: billing.CatFee, AmountMinor: dec.AppliedMinor, Currency: x.prop.Currency, BusinessDate: x.today,
			Description: fmt.Sprintf("%s (policy v%d)", label, versionNo(ev.Version)), PostedBy: &x.p.IdentityID})
		if err != nil {
			return err
		}
		feeEntry = &id
	}
	var overrideReason *string
	if in.Override != nil {
		overrideReason = &in.Override.Reason
	}
	inputs := map[string]any{"firstNightMinor": ev.Amounts.FirstNightMinor, "roomNetMinor": ev.Amounts.RoomNetMinor,
		"arrival": dates.Format(x.arrival), "timeZone": x.prop.Timezone, "creditFrom": dates.Format(ev.CreditFrom)}
	if _, err := x.tx.Exec(ctx, `INSERT INTO reservation_fee_assessments (tenant_id, property_id, id, reservation_id, kind, policy_version_id, fee_rule,
		method, cutoff_at, before_cutoff, evaluated_at, computed_minor, applied_minor, currency, fee_overridden, cutoff_overridden, override_reason,
		fee_entry_id, inputs, assessed_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
		x.p.TenantID, x.prop.ID, ids.New(), x.id, kind, ev.Version.ID, ev.Quote.Rule, ev.Quote.Method, ev.Quote.CutoffAt, ev.Quote.BeforeCutoff,
		x.now, ev.Quote.ComputedMinor, dec.AppliedMinor, x.prop.Currency, dec.FeeOverridden, dec.CutoffOverridden, overrideReason,
		feeEntry, inputs, x.p.IdentityID); err != nil {
		if db.IsUniqueViolation(err, "") {
			return httpx.Conflict(httpx.CodeInvalidTransition, "a "+kind+" fee was already assessed for this reservation")
		}
		return err
	}
	meta["policyVersionId"] = ev.Version.ID
	meta["fee"] = map[string]any{"kind": ev.Quote.Rule.Kind, "method": ev.Quote.Method, "computedMinor": ev.Quote.ComputedMinor,
		"appliedMinor": dec.AppliedMinor, "cutoffAt": ev.Quote.CutoffAt, "beforeCutoff": ev.Quote.BeforeCutoff}
	if in.Override != nil {
		meta["override"] = map[string]any{"feeOverridden": dec.FeeOverridden, "cutoffOverridden": dec.CutoffOverridden, "reason": in.Override.Reason}
	}
	return nil
}

func versionNo(v *policy.Version) int {
	if v.VersionNo == nil {
		return 0
	}
	return *v.VersionNo
}

// ---- Assessment preview for staff ----

// FeeView is a fee outcome.
type FeeView struct {
	Kind   string      `json:"kind"`
	Method string      `json:"method"`
	Amount money.Money `json:"amount"`
}

// ReleaseView is a room allocation the action would release.
type ReleaseView struct {
	RoomID     uuid.UUID `json:"roomId"`
	RoomNumber string    `json:"roomNumber"`
	StartDate  string    `json:"startDate"`
	EndDate    string    `json:"endDate"`
}

// BlockedView explains why the action is not allowed now.
type BlockedView struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// OverrideView reports what the caller may override.
type OverrideView struct {
	Permitted         bool `json:"permitted"`
	CutoffOverridable bool `json:"cutoffOverridable"`
	FeeReducible      bool `json:"feeReducible"`
}

// AssessmentView is the PolicyAssessment response: what a cancellation or no-show would do now.
type AssessmentView struct {
	Action                string        `json:"action"`
	ReservationID         uuid.UUID     `json:"reservationId"`
	ReservationStatus     string        `json:"reservationStatus"`
	Allowed               bool          `json:"allowed"`
	BlockedBy             *BlockedView  `json:"blockedBy"`
	PolicyVersionID       uuid.UUID     `json:"policyVersionId"`
	VersionNo             *int          `json:"versionNo"`
	IsLegacy              bool          `json:"isLegacy"`
	EvaluatedAt           time.Time     `json:"evaluatedAt"`
	TimeZone              string        `json:"timeZone"`
	CutoffAt              *time.Time    `json:"cutoffAt"`
	BeforeCutoff          *bool         `json:"beforeCutoff"`
	Fee                   FeeView       `json:"fee"`
	EstimatedCredits      money.Money   `json:"estimatedCredits"`
	EstimatedBalanceAfter money.Money   `json:"estimatedBalanceAfter"`
	RoomsReleased         []ReleaseView `json:"roomsReleased"`
	Override              OverrideView  `json:"override"`
}

func (m *Module) policyAssessment(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "reservationId", "reservation")
	if err != nil {
		return err
	}
	action, err := httpx.QueryEnum(c, "action", ActionCancel, ActionNoShow)
	if err != nil {
		return err
	}
	if action == "" {
		return httpx.Invalid(httpx.Field("action", "required", "must be cancel or no_show"))
	}
	p, prop, now := auth.FromContext(c), auth.PropertyFrom(c), m.Clock.Now()
	var out AssessmentView
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var r resState
		err := tx.QueryRow(ctx, `SELECT r.id, r.status, r.arrival, r.departure, f.id, r.policy_version_id FROM reservations r
			JOIN folios f ON f.reservation_id = r.id WHERE r.id = $1 AND r.property_id = $2`, id, prop.ID).
			Scan(&r.ID, &r.Status, &r.Arrival, &r.Departure, &r.FolioID, &r.PolicyVersionID)
		if db.IsNoRows(err) {
			return httpx.NotFound("reservation")
		}
		if err != nil {
			return err
		}
		ev, err := evaluate(ctx, tx, prop, r, action, now, false)
		if err != nil {
			return err
		}
		credits, err := billing.UncreditedNightCharges(ctx, tx, r.FolioID, ev.CreditFrom, nil)
		if err != nil {
			return err
		}
		totals, err := billing.FolioTotals(ctx, tx, r.FolioID)
		if err != nil {
			return err
		}
		feeCharge := int64(0)
		if ev.Quote.Method == policy.MethodCharge {
			feeCharge = ev.Quote.ComputedMinor
		}
		canOverride := p.Can(auth.PermPolicyOverride)
		out = AssessmentView{Action: action, ReservationID: r.ID, ReservationStatus: r.Status, Allowed: ev.Blocked == nil,
			PolicyVersionID: ev.Version.ID, VersionNo: ev.Version.VersionNo, IsLegacy: ev.Version.Legacy, EvaluatedAt: now,
			TimeZone: prop.Timezone, CutoffAt: ev.Quote.CutoffAt, BeforeCutoff: ev.Quote.BeforeCutoff,
			Fee:              FeeView{Kind: ev.Quote.Rule.Kind, Method: ev.Quote.Method, Amount: money.New(ev.Quote.ComputedMinor, prop.Currency)},
			EstimatedCredits: money.New(credits, prop.Currency), EstimatedBalanceAfter: money.New(totals.Balance-credits+feeCharge, prop.Currency),
			RoomsReleased: []ReleaseView{},
			Override: OverrideView{Permitted: canOverride, CutoffOverridable: canOverride && ev.cutoffOverridable(action),
				FeeReducible: canOverride && ev.Quote.ComputedMinor > 0}}
		if e, ok := ev.Blocked.(*httpx.Error); ok {
			out.BlockedBy = &BlockedView{Code: e.Code, Detail: e.Detail}
		}
		rows, err := tx.Query(ctx, `SELECT a.room_id, rm.number, to_char(lower(a.stay), 'YYYY-MM-DD'), to_char(upper(a.stay), 'YYYY-MM-DD')
			FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
			WHERE a.reservation_id = $1 AND a.status IN ('confirmed', 'in_house') ORDER BY a.line_no, lower(a.stay)`, r.ID)
		if err != nil {
			return err
		}
		rel, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ReleaseView])
		if rel != nil {
			out.RoomsReleased = rel
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
