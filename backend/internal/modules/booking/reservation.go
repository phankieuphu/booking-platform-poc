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

// upsertGuest reuses a guest with the same email and name in the tenant, otherwise creates one.
func upsertGuest(ctx context.Context, tx pgx.Tx, tenantID, propertyID uuid.UUID, g GuestInput) (uuid.UUID, error) {
	if g.Email != nil {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM guests WHERE email_normalized = $1 AND lower(first_name) = lower($2) AND lower(last_name) = lower($3)
			ORDER BY id LIMIT 1`, normEmail(g.Email), g.FirstName, g.LastName).Scan(&id)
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
		  discount, notes, hold_id, created_by)
		VALUES ($1, $2, $3, $4, $5, 'confirmed', $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
		r.TenantID, r.Prop.ID, out.ID, out.Reference, r.Source, r.Arrival, r.Departure, r.Adults, r.Children, r.PrimaryGuest,
		r.Prop.Currency, r.Totals.Room, r.Totals.Discount, r.Totals.Fee, r.Totals.Tax, r.Totals.Grand, discount, r.Notes, r.HoldID, r.Actor); err != nil {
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
		if _, err := tx.Exec(ctx, `INSERT INTO nightly_prices (tenant_id, property_id, id, reservation_id, reservation_line_id, night, revision, currency,
			rate_minor, discount_minor, tax_minor, rate_source) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			tenantID, prop.ID, id, resID, lineID, n.Date, revision, prop.Currency, n.RateMinor, n.DiscountMinor, n.TaxMinor, n.Source); err != nil {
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

// GuestSummary is a guest reference in reservation views.
type GuestSummary struct {
	ID        uuid.UUID `json:"id"`
	FirstName string    `json:"firstName"`
	LastName  string    `json:"lastName"`
	Email     *string   `json:"email"`
	Phone     *string   `json:"phone"`
	IsPrimary bool      `json:"isPrimary"`
}

// Segment is a room allocation segment of a line.
type Segment struct {
	AllocationID uuid.UUID `json:"allocationId"`
	RoomID       uuid.UUID `json:"roomId"`
	RoomNumber   string    `json:"roomNumber"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	Status       string    `json:"status"`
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

// LineView is one room line of a reservation.
type LineView struct {
	ID           uuid.UUID   `json:"id"`
	LineNo       int         `json:"lineNo"`
	RoomTypeID   uuid.UUID   `json:"roomTypeId"`
	RoomTypeCode string      `json:"roomTypeCode"`
	RoomTypeName string      `json:"roomTypeName"`
	RatePlanID   *uuid.UUID  `json:"ratePlanId"`
	Adults       int         `json:"adults"`
	Children     int         `json:"children"`
	Status       string      `json:"status"`
	CurrentRoom  *Segment    `json:"currentRoom"`
	Segments     []Segment   `json:"segments"`
	Nights       []NightView `json:"nights"`
}

// PriceView is the reservation price breakdown.
type PriceView struct {
	RoomTotal     money.Money `json:"roomTotal"`
	DiscountTotal money.Money `json:"discountTotal"`
	FeeTotal      money.Money `json:"feeTotal"`
	TaxTotal      money.Money `json:"taxTotal"`
	GrandTotal    money.Money `json:"grandTotal"`
}

// ReservationView is the staff reservation representation.
type ReservationView struct {
	ID               uuid.UUID      `json:"id"`
	PropertyID       uuid.UUID      `json:"propertyId"`
	BookingReference string         `json:"bookingReference"`
	Source           string         `json:"source"`
	Status           string         `json:"status"`
	PaymentStatus    string         `json:"paymentStatus"`
	Arrival          string         `json:"arrival"`
	Departure        string         `json:"departure"`
	Nights           int            `json:"nights"`
	Adults           int            `json:"adults"`
	Children         int            `json:"children"`
	PrimaryGuest     GuestSummary   `json:"primaryGuest"`
	Guests           []GuestSummary `json:"guests"`
	Lines            []LineView     `json:"lines"`
	Price            PriceView      `json:"price"`
	Discount         *Discount      `json:"discount"`
	FolioID          *uuid.UUID     `json:"folioId"`
	Balance          money.Money    `json:"balance"`
	Notes            string         `json:"notes"`
	CancelReason     *string        `json:"cancelReason"`
	CreatedAt        time.Time      `json:"createdAt"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	CheckedInAt      *time.Time     `json:"checkedInAt"`
	CheckedOutAt     *time.Time     `json:"checkedOutAt"`
	CancelledAt      *time.Time     `json:"cancelledAt"`
	NoShowAt         *time.Time     `json:"noShowAt"`
	Version          int            `json:"version"`
}

// loadReservation reads the full staff view. Returns 404 for reservations of other properties.
func loadReservation(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (*ReservationView, error) {
	v := &ReservationView{}
	var arrival, departure time.Time
	var room, disc, fee, tax, grand int64
	var currency string
	err := tx.QueryRow(ctx, `
		SELECT r.id, r.property_id, r.booking_reference, r.source, r.status, r.payment_status, r.arrival, r.departure, r.adults, r.children,
		       r.currency, r.room_total_minor, r.discount_total_minor, r.fee_total_minor, r.tax_total_minor, r.grand_total_minor,
		       r.discount, r.notes, r.cancel_reason, r.created_at, r.updated_at, r.checked_in_at, r.checked_out_at, r.cancelled_at,
		       r.no_show_at, r.version, f.id
		FROM reservations r LEFT JOIN folios f ON f.reservation_id = r.id
		WHERE r.id = $1 AND r.property_id = $2`, id, propertyID).
		Scan(&v.ID, &v.PropertyID, &v.BookingReference, &v.Source, &v.Status, &v.PaymentStatus, &arrival, &departure, &v.Adults, &v.Children,
			&currency, &room, &disc, &fee, &tax, &grand, &v.Discount, &v.Notes, &v.CancelReason, &v.CreatedAt, &v.UpdatedAt,
			&v.CheckedInAt, &v.CheckedOutAt, &v.CancelledAt, &v.NoShowAt, &v.Version, &v.FolioID)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("reservation")
	}
	if err != nil {
		return nil, err
	}
	v.Arrival, v.Departure, v.Nights = dates.Format(arrival), dates.Format(departure), dates.NightCount(arrival, departure)
	v.Price = PriceView{money.New(room, currency), money.New(disc, currency), money.New(fee, currency), money.New(tax, currency), money.New(grand, currency)}
	v.Balance = money.New(0, currency)
	if v.FolioID != nil {
		t, err := billing.FolioTotals(ctx, tx, *v.FolioID)
		if err != nil {
			return nil, err
		}
		v.Balance.AmountMinor = t.Balance
	}

	rows, err := tx.Query(ctx, `SELECT g.id, g.first_name, g.last_name, g.email, g.phone, rg.is_primary
		FROM reservation_guests rg JOIN guests g ON g.id = rg.guest_id WHERE rg.reservation_id = $1 ORDER BY rg.is_primary DESC, g.last_name`, id)
	if err != nil {
		return nil, err
	}
	if v.Guests, err = pgx.CollectRows(rows, pgx.RowToStructByPos[GuestSummary]); err != nil {
		return nil, err
	}
	for _, g := range v.Guests {
		if g.IsPrimary {
			v.PrimaryGuest = g
		}
	}

	rows, err = tx.Query(ctx, `SELECT l.id, l.line_no, l.room_type_id, rt.code, rt.name, l.rate_plan_id, l.adults, l.children, l.status
		FROM reservation_lines l JOIN room_types rt ON rt.id = l.room_type_id WHERE l.reservation_id = $1 ORDER BY l.line_no`, id)
	if err != nil {
		return nil, err
	}
	v.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LineView, error) {
		var l LineView
		err := r.Scan(&l.ID, &l.LineNo, &l.RoomTypeID, &l.RoomTypeCode, &l.RoomTypeName, &l.RatePlanID, &l.Adults, &l.Children, &l.Status)
		l.Segments, l.Nights = []Segment{}, []NightView{}
		return l, err
	})
	if err != nil {
		return nil, err
	}
	idx := map[uuid.UUID]int{}
	for i, l := range v.Lines {
		idx[l.ID] = i
	}
	rows, err = tx.Query(ctx, `SELECT a.reservation_line_id, a.id, a.room_id, rm.number, to_char(lower(a.stay), 'YYYY-MM-DD'),
		to_char(upper(a.stay), 'YYYY-MM-DD'), a.status
		FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
		WHERE a.reservation_id = $1 AND a.status <> 'released' ORDER BY lower(a.stay), a.created_at`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var lineID uuid.UUID
		var s Segment
		if err := rows.Scan(&lineID, &s.AllocationID, &s.RoomID, &s.RoomNumber, &s.From, &s.To, &s.Status); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := idx[lineID]; ok {
			v.Lines[i].Segments = append(v.Lines[i].Segments, s)
			seg := s
			if s.Status != "completed" || v.Lines[i].CurrentRoom == nil {
				v.Lines[i].CurrentRoom = &seg
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `SELECT reservation_line_id, night, rate_minor, discount_minor, tax_minor, revision, rate_source
		FROM nightly_prices WHERE reservation_id = $1 AND superseded_at IS NULL ORDER BY night`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lineID uuid.UUID
		var night time.Time
		var rate, d, t int64
		var nv NightView
		if err := rows.Scan(&lineID, &night, &rate, &d, &t, &nv.Revision, &nv.Source); err != nil {
			return nil, err
		}
		nv.Date, nv.Rate, nv.Discount, nv.Tax = dates.Format(night), money.New(rate, currency), money.New(d, currency), money.New(t, currency)
		if i, ok := idx[lineID]; ok {
			v.Lines[i].Nights = append(v.Lines[i].Nights, nv)
		}
	}
	return v, rows.Err()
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
