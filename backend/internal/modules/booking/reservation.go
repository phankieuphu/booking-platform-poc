package booking

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// Module wires booking endpoints.
type Module struct {
	app.Deps
	Payments *billing.Payments
}

// Limits on request size.
const (
	MaxNights       = 30
	MaxRoomsPerStay = 10
	MaxAdvanceDays  = 550
)

// GuestInput identifies or creates a guest.
type GuestInput struct {
	FirstName   string  `json:"firstName" binding:"required,min=1,max=100"`
	LastName    string  `json:"lastName" binding:"required,min=1,max=100"`
	Email       *string `json:"email" binding:"omitempty,email,max=320"`
	Phone       *string `json:"phone" binding:"omitempty,max=40"`
	Nationality *string `json:"nationality" binding:"omitempty,len=2,uppercase"`
}

func normEmail(e *string) *string {
	if e == nil {
		return nil
	}
	s := strings.ToLower(strings.TrimSpace(*e))
	return &s
}

// guestMatch controls whether upsertGuest may reuse an existing guest profile.
type guestMatch int

const (
	// matchNone always creates a new profile. Public checkout uses it: the caller has not proven
	// ownership of the email, so unverified contact details must never update or link an existing
	// profile (which could expose that profile's private fields to another property).
	matchNone guestMatch = iota
	// matchVisible reuses a profile with the same email and name only when it is already visible to
	// the acting property (created there or linked to one of its reservations).
	matchVisible
)

// upsertGuest optionally reuses a visible guest with the same email and name, otherwise creates one.
func upsertGuest(ctx context.Context, tx pgx.Tx, tenantID, propertyID uuid.UUID, g GuestInput, match guestMatch) (uuid.UUID, error) {
	if match == matchVisible && g.Email != nil {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT g.id FROM guests g WHERE `+guestVisible+`
			AND g.email_normalized = $2 AND lower(g.first_name) = lower($3) AND lower(g.last_name) = lower($4)
			ORDER BY g.id LIMIT 1`, propertyID, normEmail(g.Email), strings.TrimSpace(g.FirstName), strings.TrimSpace(g.LastName)).Scan(&id)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE guests SET phone = coalesce($2, phone), updated_at = now() WHERE id = $1`, id, g.Phone)
			return id, err
		}
		if !db.IsNoRows(err) {
			return uuid.Nil, err
		}
	}
	id := ids.New()
	_, err := tx.Exec(ctx, `INSERT INTO guests (tenant_id, id, created_property_id, first_name, last_name, email, email_normalized, phone, nationality)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, tenantID, id, propertyID, strings.TrimSpace(g.FirstName), strings.TrimSpace(g.LastName),
		g.Email, normEmail(g.Email), g.Phone, g.Nationality)
	return id, err
}

// newReservation holds everything needed to persist a confirmed reservation.
type newReservation struct {
	Prop         *auth.Property
	TenantID     uuid.UUID
	Source       string
	Arrival      time.Time
	Departure    time.Time
	Adults       int
	Children     int
	Lines        []QuoteLine
	Totals       Totals
	Discount     *Discount
	PrimaryGuest uuid.UUID
	ExtraGuests  []uuid.UUID
	Notes        string
	Actor        *uuid.UUID
	HoldID       *uuid.UUID      // public bookings convert held allocations
	Rooms        map[int]RoomRef // staff bookings insert allocations directly
	Policy       *policy.Version // pinned policy; its guest-visible terms become the agreed terms
}

type createdReservation struct {
	ID        uuid.UUID
	Reference string
	FolioID   uuid.UUID
}

// insertReservation persists a reservation, its lines, nightly price snapshots, allocations, folio
// and posted room charges, and the booking.confirmed outbox event, all in the caller's transaction.
func insertReservation(ctx context.Context, tx pgx.Tx, r newReservation) (*createdReservation, error) {
	out := &createdReservation{ID: ids.New(), Reference: ids.BookingReference()}
	var discount any
	if r.Discount != nil {
		discount = r.Discount
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO reservations (tenant_id, property_id, id, booking_reference, source, status, arrival, departure, adults, children,
		  primary_guest_id, currency, room_total_minor, discount_total_minor, fee_total_minor, tax_total_minor, grand_total_minor,
		  original_total_minor, discount, notes, hold_id, created_by, policy_version_id, agreed_terms)
		VALUES ($1, $2, $3, $4, $5, 'confirmed', $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16, $17, $18, $19, $20, $21, $22)`,
		r.TenantID, r.Prop.ID, out.ID, out.Reference, r.Source, r.Arrival, r.Departure, r.Adults, r.Children, r.PrimaryGuest,
		r.Prop.Currency, r.Totals.Room, r.Totals.Discount, r.Totals.Fee, r.Totals.Tax, r.Totals.Grand, discount, r.Notes, r.HoldID, r.Actor,
		r.Policy.ID, policy.TermsFor(r.Policy, r.Prop.Timezone)); err != nil {
		return nil, err
	}
	guests := append([]uuid.UUID{r.PrimaryGuest}, r.ExtraGuests...)
	for i, g := range guests {
		if _, err := tx.Exec(ctx, `INSERT INTO reservation_guests (tenant_id, property_id, reservation_id, guest_id, is_primary)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, r.TenantID, r.Prop.ID, out.ID, g, i == 0); err != nil {
			return nil, err
		}
	}
	var charges []billing.NightCharge
	for _, l := range r.Lines {
		lineID := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO reservation_lines (tenant_id, property_id, id, reservation_id, line_no, room_type_id, rate_plan_id, adults, children)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, r.TenantID, r.Prop.ID, lineID, out.ID, l.LineNo, l.RoomTypeID, l.RatePlanID, l.Adults, l.Children); err != nil {
			return nil, err
		}
		nc, err := insertNightlyPrices(ctx, tx, r.TenantID, r.Prop, out.ID, lineID, l, 1)
		if err != nil {
			return nil, err
		}
		charges = append(charges, nc...)
		if r.HoldID != nil {
			tag, err := tx.Exec(ctx, `UPDATE room_allocations SET status = 'confirmed', reservation_id = $3, reservation_line_id = $4, updated_at = now()
				WHERE hold_id = $1 AND line_no = $2 AND status = 'held'`, *r.HoldID, l.LineNo, out.ID, lineID)
			if err != nil {
				return nil, err
			}
			if tag.RowsAffected() != 1 {
				return nil, httpx.Conflict(httpx.CodeHoldExpired, "the hold is no longer valid; check availability again")
			}
		} else {
			room := r.Rooms[l.LineNo]
			if _, err := InsertAllocation(ctx, tx, Allocation{TenantID: r.TenantID, PropertyID: r.Prop.ID, RoomID: room.ID, ReservationID: &out.ID,
				LineID: &lineID, LineNo: l.LineNo, From: r.Arrival, To: r.Departure, Status: "confirmed"}); err != nil {
				return nil, err
			}
		}
	}
	folioID, err := billing.CreateFolio(ctx, tx, r.TenantID, r.Prop.ID, &out.ID, &r.PrimaryGuest, r.Prop.Currency)
	if err != nil {
		return nil, err
	}
	out.FolioID = folioID
	if err := billing.PostNightCharges(ctx, tx, r.TenantID, r.Prop.ID, folioID, r.Prop.Currency, charges, r.Actor); err != nil {
		return nil, err
	}
	if _, err := outbox.Enqueue(ctx, tx, r.TenantID, outbox.BookingConfirmed, "reservation", out.ID,
		map[string]any{"reservationId": out.ID, "bookingReference": out.Reference, "source": r.Source}); err != nil {
		return nil, err
	}
	return out, nil
}

// insertNightlyPrices writes one snapshot per night at the given revision and returns the charges to post.
func insertNightlyPrices(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, prop *auth.Property, resID, lineID uuid.UUID, l QuoteLine, revision int) ([]billing.NightCharge, error) {
	var out []billing.NightCharge
	for _, n := range l.Nights {
		id := ids.New()
		// Quotes priced before migration 0008 carry no tax inputs; those stay NULL (not recorded).
		var taxBps, listRate *int64
		var taxMode *string
		if n.TaxMode != "" {
			taxBps, taxMode, listRate = &n.TaxRateBps, &n.TaxMode, &n.ListRateMinor
		}
		if _, err := tx.Exec(ctx, `INSERT INTO nightly_prices (tenant_id, property_id, id, reservation_id, reservation_line_id, night, revision, currency,
			rate_minor, discount_minor, tax_minor, rate_source, tax_rate_bps, tax_mode, list_rate_minor)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
			tenantID, prop.ID, id, resID, lineID, n.Date, revision, prop.Currency, n.RateMinor, n.DiscountMinor, n.TaxMinor, n.Source,
			taxBps, taxMode, listRate); err != nil {
			return nil, err
		}
		out = append(out, billing.NightCharge{NightlyPriceID: id, LineID: lineID, LineNo: l.LineNo, Night: n.Date,
			RateMinor: n.RateMinor, DiscountMinor: n.DiscountMinor, TaxMinor: n.TaxMinor})
	}
	return out, nil
}

// recomputeTotals refreshes reservation totals from the current (non-superseded) nightly prices
// of active lines.
func recomputeTotals(ctx context.Context, tx pgx.Tx, resID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE reservations r SET
		  room_total_minor = t.room, discount_total_minor = t.disc, tax_total_minor = t.tax,
		  grand_total_minor = t.room - t.disc + r.fee_total_minor + t.tax, updated_at = now(), version = r.version + 1
		FROM (SELECT coalesce(sum(np.rate_minor), 0) AS room, coalesce(sum(np.discount_minor), 0) AS disc, coalesce(sum(np.tax_minor), 0) AS tax
		      FROM nightly_prices np JOIN reservation_lines l ON l.id = np.reservation_line_id
		      WHERE np.reservation_id = $1 AND np.superseded_at IS NULL AND l.status = 'active') t
		WHERE r.id = $1`, resID)
	return err
}

// ---- Views ----

// GuestSummary is the guest representation shared by guest and reservation endpoints.
type GuestSummary struct {
	GuestID        uuid.UUID  `json:"guestId"`
	PropertyID     *uuid.UUID `json:"propertyId"`
	FirstName      string     `json:"firstName"`
	LastName       string     `json:"lastName"`
	Email          *string    `json:"email"`
	Phone          *string    `json:"phone"`
	Preferences    *string    `json:"preferences"`
	StayCount      int        `json:"stayCount"`
	CreatedAt      time.Time  `json:"createdAt"`
	Nationality    *string    `json:"nationality"`
	DocumentNumber *string    `json:"documentNumber"`
	Notes          string     `json:"notes"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// guestCols selects GuestSummary for alias g; $1 must be the property ID.
const guestCols = `g.id, coalesce(g.created_property_id, $1), g.first_name, g.last_name, g.email, g.phone,
	(SELECT value FROM guest_preferences gp WHERE gp.guest_id = g.id AND gp.key = 'general'),
	(SELECT count(*) FROM reservation_guests rg JOIN reservations r ON r.id = rg.reservation_id
	  WHERE rg.guest_id = g.id AND r.property_id = $1 AND r.status IN ('confirmed', 'checked_in', 'checked_out'))::int,
	g.created_at, g.nationality, g.document_number, g.notes, g.updated_at`

// Assignment is a room allocation segment [startDate, endDate) of a room line.
type Assignment struct {
	AllocationID         uuid.UUID   `json:"allocationId"`
	RoomLineID           uuid.UUID   `json:"roomLineId"`
	RoomTypeID           uuid.UUID   `json:"roomTypeId"`
	RoomTypeName         string      `json:"roomTypeName"`
	RoomID               uuid.UUID   `json:"roomId"`
	RoomNumber           string      `json:"roomNumber"`
	StartDate            string      `json:"startDate"`
	EndDate              string      `json:"endDate"`
	NightlySnapshotTotal money.Money `json:"nightlySnapshotTotal"`
	Status               string      `json:"status"`
}

// NightView is a confirmed nightly price.
type NightView struct {
	Date     string      `json:"date"`
	Rate     money.Money `json:"rate"`
	Discount money.Money `json:"discount"`
	Tax      money.Money `json:"tax"`
	Revision int         `json:"revision"`
	Source   string      `json:"source"`
}

// LineView is one room line of a reservation (backend extra).
type LineView struct {
	RoomLineID   uuid.UUID   `json:"roomLineId"`
	LineNo       int         `json:"lineNo"`
	RoomTypeID   uuid.UUID   `json:"roomTypeId"`
	RoomTypeName string      `json:"roomTypeName"`
	RatePlanID   *uuid.UUID  `json:"ratePlanId"`
	Adults       int         `json:"adults"`
	Children     int         `json:"children"`
	Status       string      `json:"status"`
	Nights       []NightView `json:"nights"`
}

// PriceView is the reservation price breakdown (backend extra).
type PriceView struct {
	RoomTotal     money.Money `json:"roomTotal"`
	DiscountTotal money.Money `json:"discountTotal"`
	FeeTotal      money.Money `json:"feeTotal"`
	TaxTotal      money.Money `json:"taxTotal"`
	GrandTotal    money.Money `json:"grandTotal"`
}

// HistoryEntry is an audited action on the reservation.
type HistoryEntry struct {
	EventID    uuid.UUID `json:"eventId"`
	Action     string    `json:"action"`
	ActorEmail *string   `json:"actorEmail"`
	Reason     *string   `json:"reason"`
	OccurredAt time.Time `json:"occurredAt"`
}

// ReservationSummary is a reservation list row.
type ReservationSummary struct {
	ReservationID     uuid.UUID    `json:"reservationId"`
	PropertyID        uuid.UUID    `json:"propertyId"`
	BookingReference  string       `json:"bookingReference"`
	Source            string       `json:"source"`
	Status            string       `json:"status"`
	PaymentStatus     string       `json:"paymentStatus"`
	Arrival           string       `json:"arrival"`
	Departure         string       `json:"departure"`
	PrimaryGuestID    uuid.UUID    `json:"primaryGuestId"`
	PrimaryGuestName  string       `json:"primaryGuestName"`
	PrimaryGuestEmail *string      `json:"primaryGuestEmail"`
	RoomCount         int          `json:"roomCount"`
	RoomNumbers       []string     `json:"roomNumbers"`
	ConfirmedTotal    money.Money  `json:"confirmedTotal"`
	OriginalTotal     *money.Money `json:"originalTotal"`
	FolioID           *uuid.UUID   `json:"folioId"`
	CreatedAt         time.Time    `json:"createdAt"`
}

// summaryCols selects ReservationSummary for reservations r joined with guests g.
const summaryCols = `r.id, r.property_id, r.booking_reference, r.source, r.status, r.payment_status, to_char(r.arrival, 'YYYY-MM-DD'),
	to_char(r.departure, 'YYYY-MM-DD'), g.id, g.first_name || ' ' || g.last_name, g.email,
	(SELECT count(*) FROM reservation_lines l WHERE l.reservation_id = r.id AND l.status = 'active')::int,
	coalesce((SELECT array_agg(DISTINCT rm.number) FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
	          WHERE a.reservation_id = r.id AND a.status IN ('confirmed', 'in_house')), '{}'),
	jsonb_build_object('amountMinor', r.grand_total_minor, 'currency', r.currency),
	CASE WHEN r.original_total_minor <> r.grand_total_minor
	     THEN jsonb_build_object('amountMinor', r.original_total_minor, 'currency', r.currency) END,
	(SELECT f.id FROM folios f WHERE f.reservation_id = r.id), r.created_at`

// ReservationDetail is the full staff reservation; fields after History are backend extras.
type ReservationDetail struct {
	ReservationSummary
	Adults          int            `json:"adults"`
	Children        int            `json:"children"`
	SpecialRequests *string        `json:"specialRequests"`
	DiscountMinor   int64          `json:"discountMinor"`
	Assignments     []Assignment   `json:"assignments"`
	Guests          []GuestSummary `json:"guests"`
	History         []HistoryEntry `json:"history"`
	Lines           []LineView     `json:"lines"`
	Price           PriceView      `json:"price"`
	Discount        *Discount      `json:"discount"`
	BalanceDue      money.Money    `json:"balanceDue"`
	CancelReason    *string        `json:"cancelReason"`
	CheckedInAt     *time.Time     `json:"checkedInAt"`
	CheckedOutAt    *time.Time     `json:"checkedOutAt"`
	CancelledAt     *time.Time     `json:"cancelledAt"`
	NoShowAt        *time.Time     `json:"noShowAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	Version         int            `json:"version"`
	AffectedRooms   []AffectedRoom `json:"affectedRooms,omitempty"`
	// PolicyVersionID is the pinned policy; AgreedTerms are the guest-visible terms agreed at booking
	// (with the cutoff instants for the current arrival); TaxBreakdown groups current nights by rate.
	PolicyVersionID uuid.UUID        `json:"policyVersionId"`
	AgreedTerms     policy.StayTerms `json:"agreedTerms"`
	TaxBreakdown    []policy.TaxLine `json:"taxBreakdown"`
}

// loadReservation reads the full staff view. Returns 404 for reservations of other properties.
func loadReservation(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (*ReservationDetail, error) {
	v := &ReservationDetail{}
	var room, disc, fee, tax, grand int64
	var currency string
	var terms policy.Terms
	err := tx.QueryRow(ctx, `SELECT `+summaryCols+`, r.adults, r.children, nullif(r.notes, ''), r.discount_total_minor,
		r.currency, r.room_total_minor, r.fee_total_minor, r.tax_total_minor, r.grand_total_minor, r.discount, r.cancel_reason,
		r.checked_in_at, r.checked_out_at, r.cancelled_at, r.no_show_at, r.updated_at, r.version, r.policy_version_id, r.agreed_terms
		FROM reservations r JOIN guests g ON g.id = r.primary_guest_id WHERE r.id = $1 AND r.property_id = $2`, id, propertyID).
		Scan(&v.ReservationID, &v.PropertyID, &v.BookingReference, &v.Source, &v.Status, &v.PaymentStatus, &v.Arrival, &v.Departure,
			&v.PrimaryGuestID, &v.PrimaryGuestName, &v.PrimaryGuestEmail, &v.RoomCount, &v.RoomNumbers, &v.ConfirmedTotal,
			&v.OriginalTotal, &v.FolioID, &v.CreatedAt, &v.Adults, &v.Children, &v.SpecialRequests, &v.DiscountMinor,
			&currency, &room, &fee, &tax, &grand, &v.Discount, &v.CancelReason, &v.CheckedInAt, &v.CheckedOutAt, &v.CancelledAt,
			&v.NoShowAt, &v.UpdatedAt, &v.Version, &v.PolicyVersionID, &terms)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("reservation")
	}
	if err != nil {
		return nil, err
	}
	disc = v.DiscountMinor
	arrivalDate, _ := dates.Parse(v.Arrival)
	v.AgreedTerms = stayTerms(terms, arrivalDate)
	v.Price = PriceView{money.New(room, currency), money.New(disc, currency), money.New(fee, currency), money.New(tax, currency), money.New(grand, currency)}
	v.BalanceDue = money.New(0, currency)
	if v.FolioID != nil {
		t, err := billing.FolioTotals(ctx, tx, *v.FolioID)
		if err != nil {
			return nil, err
		}
		v.BalanceDue.AmountMinor = t.Balance
	}

	rows, err := tx.Query(ctx, `SELECT `+guestCols+` FROM reservation_guests rg JOIN guests g ON g.id = rg.guest_id
		WHERE rg.reservation_id = $2 ORDER BY rg.is_primary DESC, g.last_name, g.id`, propertyID, id)
	if err != nil {
		return nil, err
	}
	if v.Guests, err = pgx.CollectRows(rows, pgx.RowToStructByPos[GuestSummary]); err != nil {
		return nil, err
	}

	rows, err = tx.Query(ctx, `SELECT l.id, l.line_no, l.room_type_id, rt.name, l.rate_plan_id, l.adults, l.children, l.status
		FROM reservation_lines l JOIN room_types rt ON rt.id = l.room_type_id WHERE l.reservation_id = $1 ORDER BY l.line_no`, id)
	if err != nil {
		return nil, err
	}
	v.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LineView, error) {
		var l LineView
		err := r.Scan(&l.RoomLineID, &l.LineNo, &l.RoomTypeID, &l.RoomTypeName, &l.RatePlanID, &l.Adults, &l.Children, &l.Status)
		l.Nights = []NightView{}
		return l, err
	})
	if err != nil {
		return nil, err
	}
	idx := map[uuid.UUID]int{}
	for i, l := range v.Lines {
		idx[l.RoomLineID] = i
	}
	rows, err = tx.Query(ctx, `SELECT np.reservation_line_id, np.night, np.rate_minor, np.discount_minor, np.tax_minor, np.revision, np.rate_source,
		np.tax_rate_bps, np.tax_mode, l.status = 'active'
		FROM nightly_prices np JOIN reservation_lines l ON l.id = np.reservation_line_id
		WHERE np.reservation_id = $1 AND np.superseded_at IS NULL ORDER BY np.night`, id)
	if err != nil {
		return nil, err
	}
	var taxLines []QuoteLine
	for rows.Next() {
		var lineID uuid.UUID
		var night time.Time
		var rate, d, t int64
		var nv NightView
		var taxBps *int64
		var taxMode *string
		var active bool
		if err := rows.Scan(&lineID, &night, &rate, &d, &t, &nv.Revision, &nv.Source, &taxBps, &taxMode, &active); err != nil {
			rows.Close()
			return nil, err
		}
		if active {
			n := Night{RateMinor: rate, DiscountMinor: d, TaxMinor: t}
			if taxMode != nil {
				n.TaxMode, n.TaxRateBps = *taxMode, *taxBps
			}
			taxLines = append(taxLines, QuoteLine{Nights: []Night{n}})
		}
		nv.Date, nv.Rate, nv.Discount, nv.Tax = dates.Format(night), money.New(rate, currency), money.New(d, currency), money.New(t, currency)
		if i, ok := idx[lineID]; ok {
			v.Lines[i].Nights = append(v.Lines[i].Nights, nv)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	v.TaxBreakdown = quoteTaxBreakdown(taxLines, currency)

	rows, err = tx.Query(ctx, `
		SELECT a.id, a.reservation_line_id, l.room_type_id, rt.name, a.room_id, rm.number, to_char(lower(a.stay), 'YYYY-MM-DD'),
		       to_char(upper(a.stay), 'YYYY-MM-DD'),
		       jsonb_build_object('amountMinor', coalesce((SELECT sum(np.rate_minor - np.discount_minor + np.tax_minor) FROM nightly_prices np
		         WHERE np.reservation_line_id = a.reservation_line_id AND np.superseded_at IS NULL AND a.stay @> np.night), 0), 'currency', $2::text),
		       a.status
		FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
		JOIN reservation_lines l ON l.id = a.reservation_line_id JOIN room_types rt ON rt.id = l.room_type_id
		WHERE a.reservation_id = $1 AND a.status <> 'released' ORDER BY a.line_no, lower(a.stay)`, id, currency)
	if err != nil {
		return nil, err
	}
	if v.Assignments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Assignment]); err != nil {
		return nil, err
	}
	if v.Assignments == nil {
		v.Assignments = []Assignment{}
	}

	rows, err = tx.Query(ctx, `SELECT a.id, a.action, i.email, a.reason, a.occurred_at FROM audit_events a
		LEFT JOIN identities i ON i.id = a.actor_identity_id
		WHERE a.target_type = 'reservation' AND a.target_id = $1 ORDER BY a.occurred_at, a.id`, id.String())
	if err != nil {
		return nil, err
	}
	if v.History, err = pgx.CollectRows(rows, pgx.RowToStructByPos[HistoryEntry]); err != nil {
		return nil, err
	}
	if v.History == nil {
		v.History = []HistoryEntry{}
	}
	return v, nil
}

// QuoteView is the client representation of a priced quote.
type QuoteView struct {
	Currency      string          `json:"currency"`
	Arrival       string          `json:"arrival"`
	Departure     string          `json:"departure"`
	Nights        int             `json:"nights"`
	Lines         []QuoteLineView `json:"lines"`
	RoomTotal     money.Money     `json:"roomTotal"`
	DiscountTotal money.Money     `json:"discountTotal"`
	FeeTotal      money.Money     `json:"feeTotal"`
	TaxTotal      money.Money     `json:"taxTotal"`
	GrandTotal    money.Money     `json:"grandTotal"`
}

// QuoteLineView is one room in a quote.
type QuoteLineView struct {
	LineNo       int              `json:"lineNo"`
	RoomTypeID   uuid.UUID        `json:"roomTypeId"`
	RoomTypeName string           `json:"roomTypeName"`
	RatePlanID   *uuid.UUID       `json:"ratePlanId"`
	Adults       int              `json:"adults"`
	Children     int              `json:"children"`
	Nights       []QuoteNightView `json:"nights"`
	Subtotal     money.Money      `json:"subtotal"`
}

// QuoteNightView is one priced night.
type QuoteNightView struct {
	Date     string      `json:"date"`
	Rate     money.Money `json:"rate"`
	Discount money.Money `json:"discount"`
	Tax      money.Money `json:"tax"`
}

func quoteView(currency string, arrival, departure time.Time, lines []QuoteLine, t Totals, types map[uuid.UUID]RoomType) QuoteView {
	q := QuoteView{Currency: currency, Arrival: dates.Format(arrival), Departure: dates.Format(departure), Nights: dates.NightCount(arrival, departure),
		RoomTotal: money.New(t.Room, currency), DiscountTotal: money.New(t.Discount, currency), FeeTotal: money.New(t.Fee, currency),
		TaxTotal: money.New(t.Tax, currency), GrandTotal: money.New(t.Grand, currency)}
	for _, l := range lines {
		lv := QuoteLineView{LineNo: l.LineNo, RoomTypeID: l.RoomTypeID, RoomTypeName: types[l.RoomTypeID].Name, RatePlanID: l.RatePlanID,
			Adults: l.Adults, Children: l.Children}
		var sub int64
		for _, n := range l.Nights {
			lv.Nights = append(lv.Nights, QuoteNightView{Date: dates.Format(n.Date), Rate: money.New(n.RateMinor, currency),
				Discount: money.New(n.DiscountMinor, currency), Tax: money.New(n.TaxMinor, currency)})
			sub += n.RateMinor - n.DiscountMinor + n.TaxMinor
		}
		lv.Subtotal = money.New(sub, currency)
		q.Lines = append(q.Lines, lv)
	}
	return q
}
