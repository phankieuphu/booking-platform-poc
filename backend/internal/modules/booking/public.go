package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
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
	"github.com/rontech/booking-platform-poc/backend/internal/platform/idempotency"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// resolvePublic turns a published slug into a property context. Unknown, draft, and archived
// properties and suspended tenants all yield 404.
func (m *Module) resolvePublic(c *gin.Context) (*auth.Property, db.Scope, error) {
	slug := c.Param("slug")
	var tenantID, propertyID uuid.UUID
	err := m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tenant_id, property_id FROM app_resolve_public_property($1)`, slug).Scan(&tenantID, &propertyID)
	})
	if db.IsNoRows(err) {
		return nil, db.Scope{}, httpx.NotFound("property")
	}
	if err != nil {
		return nil, db.Scope{}, err
	}
	scope := db.Scope{TenantID: tenantID}
	var prop *auth.Property
	err = m.DB.InTenant(c.Request.Context(), scope, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		prop, e = auth.LoadProperty(ctx, tx, propertyID)
		return e
	})
	if err == nil && prop == nil {
		err = httpx.NotFound("property")
	}
	return prop, scope, err
}

// PublicRoomType is PublicRoomTypeCatalog; maxAdults and maxChildren are extras.
type PublicRoomType struct {
	RoomTypeID   uuid.UUID   `json:"roomTypeId"`
	Name         string      `json:"name"`
	Code         string      `json:"code"`
	Description  string      `json:"description"`
	MaxOccupancy int         `json:"maxOccupancy"`
	StartingRate money.Money `json:"startingRate"`
	Amenities    []string    `json:"amenities"`
	ImageURL     *string     `json:"imageUrl"`
	MaxAdults    int         `json:"maxAdults"`
	MaxChildren  int         `json:"maxChildren"`
}

// PublicProperty is PublicPropertyProfile; fields after roomTypes are extras.
type PublicProperty struct {
	PropertyID        uuid.UUID        `json:"propertyId"`
	Slug              string           `json:"slug"`
	Name              string           `json:"name"`
	Description       string           `json:"description"`
	Address           string           `json:"address"`
	Currency          string           `json:"currency"`
	TimeZone          string           `json:"timeZone"`
	CheckInTime       string           `json:"checkInTime"`
	CheckOutTime      string           `json:"checkOutTime"`
	BrandPrimaryColor *string          `json:"brandPrimaryColor"`
	LogoURL           *string          `json:"logoUrl"`
	RoomTypes         []PublicRoomType `json:"roomTypes"`
	Amenities         []string         `json:"amenities"`
	ContactEmail      *string          `json:"contactEmail"`
	ContactPhone      *string          `json:"contactPhone"`
	HoldMinutes       int              `json:"holdMinutes"`
	Today             string           `json:"today"`
}

func (m *Module) publicProperty(c *gin.Context) error {
	prop, scope, err := m.resolvePublic(c)
	if err != nil {
		return err
	}
	out := PublicProperty{PropertyID: prop.ID, Currency: prop.Currency, TimeZone: prop.Timezone, HoldMinutes: prop.HoldMinutes,
		Today: dates.Format(prop.BusinessDate(m.Clock.Now()))}
	err = m.DB.InTenant(c.Request.Context(), scope, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT p.slug, p.name, p.description, p.address, to_char(p.check_in_time, 'HH24:MI'),
			to_char(p.check_out_time, 'HH24:MI'), t.branding->>'brandPrimaryColor', t.branding->>'logoUrl', p.amenities, p.contact_email, p.contact_phone
			FROM properties p JOIN tenants t ON t.id = p.tenant_id WHERE p.id = $1`, prop.ID).
			Scan(&out.Slug, &out.Name, &out.Description, &out.Address, &out.CheckInTime, &out.CheckOutTime, &out.BrandPrimaryColor,
				&out.LogoURL, &out.Amenities, &out.ContactEmail, &out.ContactPhone); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT rt.id, rt.name, rt.code, rt.description, rt.max_occupancy,
			       jsonb_build_object('amountMinor', coalesce((SELECT min(rp.nightly_rate_minor) FROM rate_plans rp
			         WHERE rp.room_type_id = rt.id AND rp.is_active AND rp.is_public), rt.base_rate_minor), 'currency', $2::text),
			       rt.amenities, NULL::text, rt.max_adults, rt.max_children
			FROM room_types rt WHERE rt.property_id = $1 AND rt.is_published
			  AND EXISTS (SELECT 1 FROM rooms r WHERE r.room_type_id = rt.id AND r.is_active)
			ORDER BY rt.code`, prop.ID, prop.Currency)
		if err != nil {
			return err
		}
		out.RoomTypes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PublicRoomType])
		if out.RoomTypes == nil {
			out.RoomTypes = []PublicRoomType{}
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// stayQuery parses and validates arrival/departure/party query or body values.
func (m *Module) validateStay(prop *auth.Property, arrivalS, departureS string, adults, children int) (time.Time, time.Time, error) {
	arrival, err1 := dates.Parse(arrivalS)
	departure, err2 := dates.Parse(departureS)
	var fields []httpx.FieldError
	if err1 != nil {
		fields = append(fields, httpx.Field("arrival", "date", "must be a date in YYYY-MM-DD format"))
	}
	if err2 != nil {
		fields = append(fields, httpx.Field("departure", "date", "must be a date in YYYY-MM-DD format"))
	}
	if len(fields) > 0 {
		return arrival, departure, httpx.Invalid(fields...)
	}
	today := prop.BusinessDate(m.Clock.Now())
	if arrival.Before(today) {
		return arrival, departure, httpx.Invalid(httpx.Field("arrival", "past", "cannot be before today ("+dates.Format(today)+")"))
	}
	if arrival.After(today.AddDate(0, 0, MaxAdvanceDays)) {
		return arrival, departure, httpx.Invalid(httpx.Field("arrival", "range", fmt.Sprintf("cannot be more than %d days ahead", MaxAdvanceDays)))
	}
	if err := dates.ValidateStay(arrival, departure, MaxNights); err != nil {
		return arrival, departure, httpx.Invalid(httpx.Field("departure", "range", err.Error()))
	}
	if adults < 1 || adults > 40 || children < 0 || children > 40 {
		return arrival, departure, httpx.Invalid(httpx.Field("adults", "range", "party must have 1-40 adults and 0-40 children"))
	}
	return arrival, departure, nil
}

// NightQuote is one night of an availability quote.
type NightQuote struct {
	BusinessDate string      `json:"businessDate"`
	Rate         money.Money `json:"rate"`
	Tax          money.Money `json:"tax"`
}

// AvailabilityRoomType is PublicRoomTypeAvailability; fields after amenities are extras.
type AvailabilityRoomType struct {
	RoomTypeID       uuid.UUID    `json:"roomTypeId"`
	RoomTypeName     string       `json:"roomTypeName"`
	Code             string       `json:"code"`
	MaxOccupancy     int          `json:"maxOccupancy"`
	AvailableCount   int          `json:"availableCount"`
	NightlyBreakdown []NightQuote `json:"nightlyBreakdown"`
	TotalPerRoom     money.Money  `json:"totalPerRoom"`
	Amenities        []string     `json:"amenities"`
	Description      string       `json:"description"`
	MaxAdults        int          `json:"maxAdults"`
	MaxChildren      int          `json:"maxChildren"`
	RatePlanID       *uuid.UUID   `json:"ratePlanId"`
}

// Availability is PublicAvailabilityResponse; canAccommodateParty is an extra.
type Availability struct {
	Slug                string                 `json:"slug"`
	Arrival             string                 `json:"arrival"`
	Departure           string                 `json:"departure"`
	Nights              int                    `json:"nights"`
	Adults              int                    `json:"adults"`
	Children            int                    `json:"children"`
	Currency            string                 `json:"currency"`
	RoomTypes           []AvailabilityRoomType `json:"roomTypes"`
	CanAccommodateParty bool                   `json:"canAccommodateParty"`
}

func (m *Module) availability(ctx context.Context, scope db.Scope, prop *auth.Property, arrival, departure time.Time, adults, children int, publicOnly bool) (*Availability, error) {
	cacheKey := ""
	if publicOnly {
		if ver, ok := m.Cache.Version(ctx, "avail:"+prop.ID.String()); ok {
			cacheKey = fmt.Sprintf("avail:%s:v%d:%s:%s:%d:%d", prop.ID, ver, dates.Format(arrival), dates.Format(departure), adults, children)
			if b, ok := m.Cache.Get(ctx, cacheKey); ok {
				var a Availability
				if json.Unmarshal(b, &a) == nil {
					return &a, nil
				}
			}
		}
	}
	out := &Availability{Slug: prop.Slug, Arrival: dates.Format(arrival), Departure: dates.Format(departure), Nights: dates.NightCount(arrival, departure),
		Adults: adults, Children: children, Currency: prop.Currency, RoomTypes: []AvailabilityRoomType{}}
	err := m.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		types, order, err := loadRoomTypes(ctx, tx, prop.ID)
		if err != nil {
			return err
		}
		counts, err := AvailableCounts(ctx, tx, prop.ID, arrival, departure, m.Clock.Now())
		if err != nil {
			return err
		}
		rules, err := loadRules(ctx, tx, prop.ID, arrival, departure)
		if err != nil {
			return err
		}
		pol, err := policy.Resolve(ctx, tx, prop, m.Clock.Now())
		if err != nil {
			return err
		}
		capacity, adultCap := 0, 0
		for _, id := range order {
			rt := types[id]
			if publicOnly && !rt.Published {
				continue
			}
			base, planID, err := resolveRate(ctx, tx, rt, nil, publicOnly, "")
			if err != nil {
				return err
			}
			priced, totals := PriceLines([]QuoteLine{{LineNo: 1, RoomTypeID: id, BaseRate: base}}, arrival, departure, rules, nil, pol.Rules.Tax)
			row := AvailabilityRoomType{RoomTypeID: id, Code: rt.Code, RoomTypeName: rt.Name, Description: rt.Description, MaxAdults: rt.MaxAdults,
				MaxChildren: rt.MaxChildren, MaxOccupancy: rt.MaxOccupancy, Amenities: rt.Amenities, AvailableCount: counts[id], RatePlanID: planID,
				TotalPerRoom: money.New(totals.Grand, prop.Currency)}
			for _, n := range priced[0].Nights {
				row.NightlyBreakdown = append(row.NightlyBreakdown, NightQuote{BusinessDate: dates.Format(n.Date),
					Rate: money.New(n.RateMinor, prop.Currency), Tax: money.New(n.TaxMinor, prop.Currency)})
			}
			out.RoomTypes = append(out.RoomTypes, row)
			capacity += counts[id] * rt.MaxOccupancy
			adultCap += counts[id] * rt.MaxAdults
		}
		out.CanAccommodateParty = capacity >= adults+children && adultCap >= adults
		return nil
	})
	if err != nil {
		return nil, err
	}
	if cacheKey != "" {
		if b, err := json.Marshal(out); err == nil {
			m.Cache.Set(ctx, cacheKey, b, 30*time.Second)
		}
	}
	return out, nil
}

func (m *Module) publicAvailability(c *gin.Context) error {
	prop, scope, err := m.resolvePublic(c)
	if err != nil {
		return err
	}
	adults, err := httpx.QueryInt(c, "adults", 1, 1, 40)
	if err != nil {
		return err
	}
	children, err := httpx.QueryInt(c, "children", 0, 0, 40)
	if err != nil {
		return err
	}
	arrival, departure, err := m.validateStay(prop, c.Query("arrival"), c.Query("departure"), adults, children)
	if err != nil {
		return err
	}
	a, err := m.availability(c.Request.Context(), scope, prop, arrival, departure, adults, children, true)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, a)
	return nil
}

// ---- Holds ----

type holdRoomInput struct {
	RoomTypeID uuid.UUID  `json:"roomTypeId" binding:"required"`
	Quantity   int        `json:"quantity" binding:"required,min=1,max=10"`
	RatePlanID *uuid.UUID `json:"ratePlanId"`
}

type holdInput struct {
	Arrival   string          `json:"arrival" binding:"required,date"`
	Departure string          `json:"departure" binding:"required,date"`
	Adults    int             `json:"adults" binding:"required,min=1,max=40"`
	Children  int             `json:"children" binding:"min=0,max=40"`
	RoomLines []holdRoomInput `json:"roomLines" binding:"required,min=1,max=10,dive"`
}

// storedQuote is the immutable quote persisted with a hold.
type storedQuote struct {
	Lines  []QuoteLine `json:"lines"`
	Totals Totals      `json:"totals"`
}

// distributeParty assigns adults and children to rooms, at least one adult per room, within each
// room type's limits. It fails when the selected rooms cannot hold the party.
func distributeParty(lines []QuoteLine, types map[uuid.UUID]RoomType, adults, children int) error {
	if adults < len(lines) {
		return httpx.Invalid(httpx.Field("adults", "too_few", "each room needs at least one adult"))
	}
	for i := range lines {
		lines[i].Adults, lines[i].Children = 1, 0
	}
	remA, remC := adults-len(lines), children
	for i := range lines {
		rt := types[lines[i].RoomTypeID]
		add := min(remA, rt.MaxAdults-1, rt.MaxOccupancy-1)
		lines[i].Adults += add
		remA -= add
	}
	for i := range lines {
		rt := types[lines[i].RoomTypeID]
		add := min(remC, rt.MaxChildren, rt.MaxOccupancy-lines[i].Adults)
		if add > 0 {
			lines[i].Children += add
			remC -= add
		}
	}
	if remA > 0 || remC > 0 {
		return httpx.Invalid(httpx.Field("roomLines", "capacity", "the selected rooms cannot accommodate the party"))
	}
	return nil
}

// HoldLine is HoldQuoteLine: one room type (and rate plan) group in a hold quote.
type HoldLine struct {
	RoomTypeID   uuid.UUID   `json:"roomTypeId"`
	RoomTypeName string      `json:"roomTypeName"`
	RatePlanID   *uuid.UUID  `json:"ratePlanId"`
	Quantity     int         `json:"quantity"`
	Nights       int         `json:"nights"`
	Subtotal     money.Money `json:"subtotal"`
}

// HoldResponse is CreateHoldResponse; discountTotal and rooms (per-room nightly detail) are extras.
// policy carries the guest-visible terms pinned to the hold (shown before checkout).
type HoldResponse struct {
	HoldToken     string           `json:"holdToken"`
	ExpiresAt     time.Time        `json:"expiresAt"`
	Arrival       string           `json:"arrival"`
	Departure     string           `json:"departure"`
	Lines         []HoldLine       `json:"lines"`
	RoomSubtotal  money.Money      `json:"roomSubtotal"`
	FeesTotal     money.Money      `json:"feesTotal"`
	TaxTotal      money.Money      `json:"taxTotal"`
	GrandTotal    money.Money      `json:"grandTotal"`
	DiscountTotal money.Money      `json:"discountTotal"`
	Rooms         []QuoteLineView  `json:"rooms"`
	TaxBreakdown  []policy.TaxLine `json:"taxBreakdown"`
	Policy        policy.StayTerms `json:"policy"`
}

func holdResponse(token string, expires time.Time, currency string, arrival, departure time.Time, lines []QuoteLine, t Totals, types map[uuid.UUID]RoomType) HoldResponse {
	q := quoteView(currency, arrival, departure, lines, t, types)
	r := HoldResponse{HoldToken: token, ExpiresAt: expires, Arrival: q.Arrival, Departure: q.Departure, RoomSubtotal: q.RoomTotal,
		FeesTotal: q.FeeTotal, TaxTotal: q.TaxTotal, GrandTotal: q.GrandTotal, DiscountTotal: q.DiscountTotal, Rooms: q.Lines,
		TaxBreakdown: quoteTaxBreakdown(lines, currency)}
	idx := map[string]int{}
	for _, l := range q.Lines {
		key := l.RoomTypeID.String()
		if l.RatePlanID != nil {
			key += l.RatePlanID.String()
		}
		i, ok := idx[key]
		if !ok {
			i = len(r.Lines)
			idx[key] = i
			r.Lines = append(r.Lines, HoldLine{RoomTypeID: l.RoomTypeID, RoomTypeName: l.RoomTypeName, RatePlanID: l.RatePlanID,
				Nights: q.Nights, Subtotal: money.New(0, currency)})
		}
		r.Lines[i].Quantity++
		r.Lines[i].Subtotal.AmountMinor += l.Subtotal.AmountMinor
	}
	return r
}

func (m *Module) createHold(c *gin.Context) error {
	prop, scope, err := m.resolvePublic(c)
	if err != nil {
		return err
	}
	var in holdInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	arrival, departure, err := m.validateStay(prop, in.Arrival, in.Departure, in.Adults, in.Children)
	if err != nil {
		return err
	}
	// Online same-day arrivals close at the property's local arrival cutoff.
	if now := m.Clock.Now(); arrival.Equal(prop.BusinessDate(now)) && !now.Before(dates.LocalInstant(arrival, prop.ArrivalCutoff, prop.Location)) {
		return httpx.Invalid(httpx.Field("arrival", "cutoff", "same-day online booking closed at the property's arrival cutoff; please contact the hotel"))
	}
	total := 0
	for _, r := range in.RoomLines {
		total += r.Quantity
	}
	if total > MaxRoomsPerStay {
		return httpx.Invalid(httpx.Field("roomLines", "max", fmt.Sprintf("at most %d rooms per booking", MaxRoomsPerStay)))
	}
	token, hash := ids.Token()
	holdID := ids.New()
	now := m.Clock.Now()
	expires := now.Add(time.Duration(prop.HoldMinutes) * time.Minute)
	var resp HoldResponse
	err = m.DB.InTenant(c.Request.Context(), scope, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := ExpireHolds(ctx, tx, prop.ID, now); err != nil {
			return err
		}
		types, _, err := loadRoomTypes(ctx, tx, prop.ID)
		if err != nil {
			return err
		}
		var lines []QuoteLine
		var reqs []LineRequest
		for i, r := range in.RoomLines {
			field := fmt.Sprintf("roomLines[%d]", i)
			rt, ok := types[r.RoomTypeID]
			if !ok || !rt.Published {
				return httpx.Invalid(httpx.Field(field+".roomTypeId", "not_found", "room type not found"))
			}
			base, planID, err := resolveRate(ctx, tx, rt, r.RatePlanID, true, field+".ratePlanId")
			if err != nil {
				return err
			}
			for q := 0; q < r.Quantity; q++ {
				n := len(lines) + 1
				lines = append(lines, QuoteLine{LineNo: n, RoomTypeID: rt.ID, RatePlanID: planID, BaseRate: base})
				reqs = append(reqs, LineRequest{LineNo: n, RoomTypeID: rt.ID, Field: field})
			}
		}
		if err := distributeParty(lines, types, in.Adults, in.Children); err != nil {
			return err
		}
		rules, err := loadRules(ctx, tx, prop.ID, arrival, departure)
		if err != nil {
			return err
		}
		// The policy in effect when the quote is created is pinned to the hold and its booking.
		pol, err := policy.Resolve(ctx, tx, prop, now)
		if err != nil {
			return err
		}
		priced, totals := PriceLines(lines, arrival, departure, rules, nil, pol.Rules.Tax)
		rooms, err := AllocateRooms(ctx, tx, prop.ID, reqs, arrival, departure)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO holds (tenant_id, property_id, id, token_hash, arrival, departure, adults, children, currency, quote,
			total_minor, expires_at, created_at, policy_version_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`, scope.TenantID, prop.ID, holdID, hash, arrival, departure,
			in.Adults, in.Children, prop.Currency, storedQuote{priced, totals}, totals.Grand, expires, now, pol.ID); err != nil {
			return err
		}
		for _, l := range priced {
			if _, err := InsertAllocation(ctx, tx, Allocation{TenantID: scope.TenantID, PropertyID: prop.ID, RoomID: rooms[l.LineNo].ID,
				HoldID: &holdID, LineNo: l.LineNo, From: arrival, To: departure, Status: "held"}); err != nil {
				return err
			}
		}
		resp = holdResponse(token, expires, prop.Currency, arrival, departure, priced, totals, types)
		resp.Policy = policy.TermsFor(pol, prop.Timezone).ForStay(arrival, prop.Location)
		return nil
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	m.Cache.MirrorHold(c.Request.Context(), holdID.String(), expires)
	c.JSON(http.StatusCreated, resp)
	return nil
}

// ---- Bookings ----

type paymentInput struct {
	Method         string `json:"method" binding:"required,oneof=simulated_card pay_at_property"`
	SimulatorToken string `json:"simulatorToken" binding:"omitempty,max=64"`
	Amount         string `json:"amount" binding:"omitempty,oneof=full deposit"`
}

type bookingGuest struct {
	FirstName string  `json:"firstName" binding:"required,min=1,max=100"`
	LastName  string  `json:"lastName" binding:"required,min=1,max=100"`
	Email     string  `json:"email" binding:"required,email,max=320"`
	Phone     *string `json:"phone" binding:"omitempty,max=40"`
}

type bookingExtraGuest struct {
	FirstName string `json:"firstName" binding:"required,min=1,max=100"`
	LastName  string `json:"lastName" binding:"required,min=1,max=100"`
}

type bookingInput struct {
	HoldToken        string              `json:"holdToken" binding:"required,min=20,max=100"`
	PrimaryGuest     bookingGuest        `json:"primaryGuest" binding:"required"`
	AdditionalGuests []bookingExtraGuest `json:"additionalGuests" binding:"max=40,dive"`
	SpecialRequests  string              `json:"specialRequests" binding:"max=2000"`
	Payment          *paymentInput       `json:"payment"`
}

// BookingResponse is CreatePublicBookingResponse; payment details are extras.
type BookingResponse struct {
	BookingReference string           `json:"bookingReference"`
	ReservationID    uuid.UUID        `json:"reservationId"`
	ReservationState string           `json:"reservationState"`
	PaymentState     string           `json:"paymentState"`
	ConfirmedTotal   money.Money      `json:"confirmedTotal"`
	Arrival          string           `json:"arrival"`
	Departure        string           `json:"departure"`
	PropertyName     string           `json:"propertyName"`
	OperationID      *uuid.UUID       `json:"operationId"`
	StatusURL        *string          `json:"statusUrl"`
	PaymentAmount    *money.Money     `json:"paymentAmount,omitempty"`
	PaymentFailure   *string          `json:"paymentFailureCode,omitempty"`
	PolicyVersionID  uuid.UUID        `json:"policyVersionId"`
	AgreedTerms      policy.StayTerms `json:"agreedTerms"`
	TaxBreakdown     []policy.TaxLine `json:"taxBreakdown"`
	operationPending bool
}

const depositBps = 3000 // 30% deposit for "deposit" payments (POC default)

func (m *Module) createBooking(c *gin.Context) error {
	prop, scope, err := m.resolvePublic(c)
	if err != nil {
		return err
	}
	key, err := idempotency.Key(c)
	if err != nil {
		return err
	}
	var in bookingInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.Payment != nil && in.Payment.Method == "simulated_card" {
		if in.Payment.SimulatorToken == "" {
			in.Payment.SimulatorToken = billing.TokenApprove
		}
		if !billing.ValidToken(in.Payment.SimulatorToken) {
			return httpx.Invalid(httpx.Field("payment.simulatorToken", "oneof", "must be one of sim_approve sim_decline sim_async_approve sim_async_decline sim_timeout"))
		}
	}
	fp := idempotency.Fingerprint(prop.ID, in)
	scopeKey := "public.booking:" + prop.ID.String()
	now := m.Clock.Now()
	var resID uuid.UUID
	var opID *uuid.UUID
	status := http.StatusCreated
	err = m.DB.InTenant(c.Request.Context(), scope, func(ctx context.Context, tx pgx.Tx) error {
		prior, err := idempotency.Begin(ctx, tx, scope.TenantID, scopeKey, key, fp)
		if err != nil {
			return err
		}
		if prior != nil {
			resID, status = prior.ResourceID, prior.Status
			return nil
		}
		var holdID uuid.UUID
		var holdStatus string
		var expiresAt time.Time
		var arrival, departure time.Time
		var adults, children int
		var q storedQuote
		var policyVersionID uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id, status, expires_at, arrival, departure, adults, children, quote, policy_version_id FROM holds
			WHERE token_hash = $1 AND property_id = $2 FOR UPDATE`, ids.HashToken(in.HoldToken), prop.ID).
			Scan(&holdID, &holdStatus, &expiresAt, &arrival, &departure, &adults, &children, &q, &policyVersionID)
		if db.IsNoRows(err) {
			return httpx.NotFound("hold")
		}
		if err != nil {
			return err
		}
		if holdStatus == "consumed" {
			return httpx.Conflict("HOLD_CONSUMED", "this hold was already used for a booking")
		}
		if holdStatus != "active" || !now.Before(expiresAt) {
			return httpx.Conflict(httpx.CodeHoldExpired, "the hold has expired; check availability again").With("expiredAt", expiresAt)
		}
		// The booking keeps the terms pinned when the quote was created, even if a newer policy was
		// published or activated while the guest was checking out.
		pol, err := policy.PinnedRules(ctx, tx, prop, policyVersionID)
		if err != nil {
			return err
		}
		email := in.PrimaryGuest.Email
		primary, err := upsertGuest(ctx, tx, scope.TenantID, prop.ID, GuestInput{FirstName: in.PrimaryGuest.FirstName,
			LastName: in.PrimaryGuest.LastName, Email: &email, Phone: in.PrimaryGuest.Phone}, matchNone)
		if err != nil {
			return err
		}
		var extra []uuid.UUID
		for _, g := range in.AdditionalGuests {
			id, err := upsertGuest(ctx, tx, scope.TenantID, prop.ID, GuestInput{FirstName: g.FirstName, LastName: g.LastName}, matchNone)
			if err != nil {
				return err
			}
			extra = append(extra, id)
		}
		created, err := insertReservation(ctx, tx, newReservation{Prop: prop, TenantID: scope.TenantID, Arrival: arrival,
			Departure: departure, Adults: adults, Children: children, Lines: q.Lines, Totals: q.Totals, PrimaryGuest: primary,
			ExtraGuests: extra, Notes: in.SpecialRequests, HoldID: &holdID, Source: "direct_web", Policy: pol})
		if err != nil {
			return err
		}
		resID = created.ID
		if _, err := tx.Exec(ctx, `UPDATE holds SET status = 'consumed', reservation_id = $2 WHERE id = $1`, holdID, created.ID); err != nil {
			return err
		}
		if in.Payment != nil && in.Payment.Method == "simulated_card" && q.Totals.Grand > 0 {
			amount := q.Totals.Grand
			purpose := "payment"
			if in.Payment.Amount == "deposit" {
				amount, purpose = max(money.ApplyBps(q.Totals.Grand, depositBps), 1), "deposit"
			}
			id, err := m.Payments.RequestCapture(ctx, tx, billing.CaptureRequest{TenantID: scope.TenantID, PropertyID: prop.ID,
				FolioID: created.FolioID, AmountMinor: amount, Currency: prop.Currency, Method: billing.MethodSimulated, Purpose: purpose,
				Token: in.Payment.SimulatorToken, BusinessDate: prop.BusinessDate(now)})
			if err != nil {
				return err
			}
			opID = &id
		}
		return idempotency.Complete(ctx, tx, scope.TenantID, scopeKey, key, http.StatusCreated, "reservation", created.ID)
	})
	if err != nil {
		return err
	}
	if opID != nil {
		// Best-effort synchronous capture; the outbox worker reconciles if this is interrupted.
		if err := m.Payments.Process(c.Request.Context(), scope.TenantID, *opID); err != nil {
			slog.WarnContext(c.Request.Context(), "inline capture deferred to worker", "operationId", *opID, "err", err)
		}
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	resp, err := m.bookingResponse(c.Request.Context(), scope, prop, resID)
	if err != nil {
		return err
	}
	// 202 while an online payment is still being processed; the client polls statusUrl.
	if resp.operationPending {
		status = http.StatusAccepted
	} else if status == http.StatusAccepted {
		status = http.StatusCreated
	}
	c.JSON(status, resp)
	return nil
}

func (m *Module) bookingResponse(ctx context.Context, scope db.Scope, prop *auth.Property, resID uuid.UUID) (*BookingResponse, error) {
	var out BookingResponse
	err := m.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		v, err := loadReservation(ctx, tx, prop.ID, resID)
		if err != nil {
			return err
		}
		out = BookingResponse{BookingReference: v.BookingReference, ReservationID: v.ReservationID, ReservationState: v.Status,
			PaymentState: v.PaymentStatus, ConfirmedTotal: v.ConfirmedTotal, Arrival: v.Arrival, Departure: v.Departure, PropertyName: prop.Name,
			PolicyVersionID: v.PolicyVersionID, AgreedTerms: v.AgreedTerms, TaxBreakdown: v.TaxBreakdown}
		var opID uuid.UUID
		var status, currency string
		var amount int64
		var failure *string
		err = tx.QueryRow(ctx, `SELECT o.id, o.status, o.amount_minor, o.currency, o.failure_code FROM payment_operations o
			JOIN folios f ON f.id = o.folio_id WHERE f.reservation_id = $1 AND o.kind = 'capture' ORDER BY o.created_at LIMIT 1`, resID).
			Scan(&opID, &status, &amount, &currency, &failure)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		url := "/api/v1/public/payment-operations/" + opID.String()
		amt := money.New(amount, currency)
		out.OperationID, out.StatusURL, out.PaymentAmount, out.PaymentFailure = &opID, &url, &amt, failure
		switch status {
		case "pending":
			out.PaymentState, out.operationPending = "pending", true
		case "failed":
			out.PaymentState = "failed"
		}
		return nil
	})
	return &out, err
}

// ---- Reservation lookup ----

type lookupInput struct {
	BookingReference string `json:"bookingReference" binding:"required,min=6,max=40"`
	Email            string `json:"email" binding:"required,email,max=320"`
}

// RoomSummary groups booked rooms by type.
type RoomSummary struct {
	RoomTypeName string `json:"roomTypeName"`
	Quantity     int    `json:"quantity"`
}

// LookupView is PublicReservationLookupResponse: a bounded view for guests.
type LookupView struct {
	BookingReference string        `json:"bookingReference"`
	PropertyName     string        `json:"propertyName"`
	PropertySlug     string        `json:"propertySlug"`
	ReservationState string        `json:"reservationState"`
	PaymentState     string        `json:"paymentState"`
	Arrival          string        `json:"arrival"`
	Departure        string        `json:"departure"`
	GuestName        string        `json:"guestName"`
	RoomSummary      []RoomSummary `json:"roomSummary"`
	ConfirmedTotal   money.Money   `json:"confirmedTotal"`
	BalanceDue       money.Money   `json:"balanceDue"`
	// AgreedTerms summarises the pinned cancellation, no-show, and tax terms (no personal data).
	AgreedTerms policy.StayTerms `json:"agreedTerms"`
	TaxTotal    money.Money      `json:"taxTotal"`
}

// lookup returns a bounded reservation view when the booking reference and guest email match.
// Mismatches and unknown references give the same 404, and attempts are rate-limited per client.
func (m *Module) lookup(c *gin.Context) error {
	if !m.Cache.Allow(c.Request.Context(), "lookup:"+c.ClientIP(), m.Cfg.LookupRateLimit, m.Cfg.LookupRateWindow) {
		return httpx.NewError(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many lookup attempts, try again later")
	}
	var in lookupInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	ref := ids.NormalizeBookingReference(in.BookingReference)
	var tenantID, propertyID, resID uuid.UUID
	err := m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tenant_id, property_id, reservation_id FROM app_resolve_booking_reference($1)`, ref).
			Scan(&tenantID, &propertyID, &resID)
	})
	notFound := httpx.NotFound("reservation")
	if db.IsNoRows(err) {
		return notFound
	}
	if err != nil {
		return err
	}
	var out LookupView
	err = m.DB.InTenant(c.Request.Context(), db.Scope{TenantID: tenantID}, func(ctx context.Context, tx pgx.Tx) error {
		var match bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reservation_guests rg JOIN guests g ON g.id = rg.guest_id
			WHERE rg.reservation_id = $1 AND rg.is_primary AND g.email_normalized = $2)`, resID, strings.ToLower(strings.TrimSpace(in.Email))).Scan(&match); err != nil {
			return err
		}
		if !match {
			return notFound
		}
		v, err := loadReservation(ctx, tx, propertyID, resID)
		if err != nil {
			return err
		}
		var propName, propSlug string
		if err := tx.QueryRow(ctx, `SELECT name, slug FROM properties WHERE id = $1`, propertyID).Scan(&propName, &propSlug); err != nil {
			return err
		}
		var first, last string
		if err := tx.QueryRow(ctx, `SELECT first_name, last_name FROM guests WHERE id = $1`, v.PrimaryGuestID).Scan(&first, &last); err != nil {
			return err
		}
		initial := ""
		if r := []rune(last); len(r) > 0 {
			initial = " " + string(r[0]) + "."
		}
		out = LookupView{BookingReference: v.BookingReference, PropertyName: propName, PropertySlug: propSlug, ReservationState: v.Status,
			PaymentState: v.PaymentStatus, Arrival: v.Arrival, Departure: v.Departure, GuestName: first + initial,
			RoomSummary: []RoomSummary{}, ConfirmedTotal: v.ConfirmedTotal, BalanceDue: v.BalanceDue, AgreedTerms: v.AgreedTerms,
			TaxTotal: v.Price.TaxTotal}
		idx := map[string]int{}
		for _, l := range v.Lines {
			if l.Status != "active" {
				continue
			}
			if i, ok := idx[l.RoomTypeName]; ok {
				out.RoomSummary[i].Quantity++
			} else {
				idx[l.RoomTypeName] = len(out.RoomSummary)
				out.RoomSummary = append(out.RoomSummary, RoomSummary{RoomTypeName: l.RoomTypeName, Quantity: 1})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
