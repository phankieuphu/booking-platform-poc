package policy

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

type previewInput struct {
	Arrival            string     `json:"arrival" binding:"required,date"`
	Departure          string     `json:"departure" binding:"required,date"`
	Rooms              int        `json:"rooms" binding:"omitempty,min=1,max=10"`
	NightlyRateMinor   *int64     `json:"nightlyRateMinor" binding:"omitempty,min=0,max=100000000000"`
	RoomTypeID         *uuid.UUID `json:"roomTypeId"`
	CompareToVersionID *uuid.UUID `json:"compareToVersionId"`
}

// PreviewSample echoes the representative booking.
type PreviewSample struct {
	Arrival     string      `json:"arrival"`
	Departure   string      `json:"departure"`
	Nights      int         `json:"nights"`
	Rooms       int         `json:"rooms"`
	NightlyRate money.Money `json:"nightlyRate"`
}

// PreviewOutcome is what a version would do to the sample booking.
type PreviewOutcome struct {
	PolicyVersionID       uuid.UUID   `json:"policyVersionId"`
	VersionNo             *int        `json:"versionNo"`
	IsLegacy              bool        `json:"isLegacy"`
	RoomTotal             money.Money `json:"roomTotal"`
	TaxTotal              money.Money `json:"taxTotal"`
	GrandTotal            money.Money `json:"grandTotal"`
	TaxBreakdown          []TaxLine   `json:"taxBreakdown"`
	FreeCancellationUntil *time.Time  `json:"freeCancellationUntil"`
	CancellationFeeBefore money.Money `json:"cancellationFeeBeforeCutoff"`
	CancellationFeeAfter  money.Money `json:"cancellationFeeAfterCutoff"`
	NoShowFrom            time.Time   `json:"noShowFrom"`
	NoShowFee             money.Money `json:"noShowFee"`
	NextInvoiceNumber     string      `json:"nextInvoiceNumber"`
}

// Preview is the PolicyPreview response.
type Preview struct {
	Sample  PreviewSample  `json:"sample"`
	Draft   PreviewOutcome `json:"draft"`
	Compare PreviewOutcome `json:"compareTo"`
}

// Outcome applies rules to a representative stay of rooms x nights at a nightly list rate.
func Outcome(v *Version, arrival, departure time.Time, rooms int, rate int64, currency string, loc *time.Location, nextSeq int64) PreviewOutcome {
	nights := dates.Nights(arrival, departure)
	var room, tax, first int64
	for i := range nights {
		t := ApplyTax(rate, 0, v.Rules.Tax)
		room += t.RateMinor * int64(rooms)
		tax += t.TaxMinor * int64(rooms)
		if i == 0 {
			first = (t.RateMinor + t.TaxMinor) * int64(rooms)
		}
	}
	amounts := StayAmounts{FirstNightMinor: first, RoomNetMinor: room}
	_, before := FeeAmount(v.Rules.Cancellation.FeeBeforeCutoff, amounts)
	_, after := FeeAmount(v.Rules.Cancellation.FeeAfterCutoff, amounts)
	if v.Rules.Cancellation.Cutoff == nil {
		after = before
	}
	_, noShow := FeeAmount(v.Rules.NoShow.Fee, amounts)
	mode, bps := v.Rules.Tax.Mode, v.Rules.Tax.RateBps
	return PreviewOutcome{PolicyVersionID: v.ID, VersionNo: v.VersionNo, IsLegacy: v.Legacy,
		RoomTotal: money.New(room, currency), TaxTotal: money.New(tax, currency), GrandTotal: money.New(room+tax, currency),
		TaxBreakdown:          []TaxLine{{Mode: &mode, RateBps: &bps, Taxable: money.New(room, currency), Tax: money.New(tax, currency)}},
		FreeCancellationUntil: CancellationCutoffAt(v.Rules.Cancellation.Cutoff, arrival, loc),
		CancellationFeeBefore: money.New(before, currency), CancellationFeeAfter: money.New(after, currency),
		NoShowFrom: NoShowFrom(v.Rules.NoShow, arrival, loc), NoShowFee: money.New(noShow, currency),
		NextInvoiceNumber: FormatInvoiceNumber(v.Rules.Invoice, nextSeq)}
}

// preview shows the effect of a draft on a representative booking next to the version that applies
// to new bookings now (or compareToVersionId). Nothing is written.
func (m *Module) preview(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "versionId", "policy version")
	if err != nil {
		return err
	}
	var in previewInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	arrival, _ := dates.Parse(in.Arrival)
	departure, _ := dates.Parse(in.Departure)
	if err := dates.ValidateStay(arrival, departure, 30); err != nil {
		return httpx.Invalid(httpx.Field("departure", "range", err.Error()))
	}
	if (in.NightlyRateMinor == nil) == (in.RoomTypeID == nil) {
		return httpx.Invalid(httpx.Field("nightlyRateMinor", "exclusive", "give exactly one of nightlyRateMinor or roomTypeId"))
	}
	if in.Rooms == 0 {
		in.Rooms = 1
	}
	prop, now := auth.PropertyFrom(c), m.Clock.Now()
	var out Preview
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		draft, err := LoadVersion(ctx, tx, prop, id)
		if err != nil {
			return err
		}
		if draft.Status != StatusDraft {
			return httpx.Conflict(CodeNotDraft, "only drafts can be previewed; published versions are shown in the overview")
		}
		var cmp *Version
		if in.CompareToVersionID != nil {
			if cmp, err = LoadVersion(ctx, tx, prop, *in.CompareToVersionID); err != nil {
				return err
			}
		} else if cmp, err = Resolve(ctx, tx, prop, now); err != nil {
			return err
		}
		rate := int64(0)
		if in.NightlyRateMinor != nil {
			rate = *in.NightlyRateMinor
		} else {
			err := tx.QueryRow(ctx, `SELECT base_rate_minor FROM room_types WHERE id = $1 AND property_id = $2`, *in.RoomTypeID, prop.ID).Scan(&rate)
			if db.IsNoRows(err) {
				return httpx.Invalid(httpx.Field("roomTypeId", "not_found", "room type not found"))
			}
			if err != nil {
				return err
			}
		}
		var next int64 = 1
		if err := tx.QueryRow(ctx, `SELECT next_value FROM document_sequences WHERE property_id = $1 AND kind = 'invoice'`, prop.ID).Scan(&next); err != nil && !db.IsNoRows(err) {
			return err
		}
		out = Preview{Sample: PreviewSample{Arrival: in.Arrival, Departure: in.Departure, Nights: dates.NightCount(arrival, departure),
			Rooms: in.Rooms, NightlyRate: money.New(rate, prop.Currency)},
			Draft:   Outcome(draft, arrival, departure, in.Rooms, rate, prop.Currency, prop.Location, next),
			Compare: Outcome(cmp, arrival, departure, in.Rooms, rate, prop.Currency, prop.Location, next)}
		return nil
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
