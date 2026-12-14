package booking

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

type staffLineInput struct {
	RoomTypeID uuid.UUID  `json:"roomTypeId" binding:"required"`
	RatePlanID *uuid.UUID `json:"ratePlanId"`
	RoomID     *uuid.UUID `json:"roomId"`
	Adults     int        `json:"adults" binding:"required,min=1,max=20"`
	Children   int        `json:"children" binding:"min=0,max=20"`
}

type discountInput struct {
	Kind   string `json:"kind" binding:"required,oneof=percent amount"`
	Value  int64  `json:"value" binding:"required,gt=0,lte=9007199254740991"`
	Reason string `json:"reason" binding:"required,min=1,max=300"`
}

type staffReservationInput struct {
	Source           string           `json:"source" binding:"required,oneof=walk_in phone email staff online"`
	Arrival          string           `json:"arrival" binding:"required,date"`
	Departure        string           `json:"departure" binding:"required,date"`
	Lines            []staffLineInput `json:"lines" binding:"required,min=1,max=10,dive"`
	GuestID          *uuid.UUID       `json:"guestId"`
	Guest            *GuestInput      `json:"guest"`
	AdditionalGuests []uuid.UUID      `json:"additionalGuestIds" binding:"max=40"`
	Discount         *discountInput   `json:"discount"`
	Notes            string           `json:"notes" binding:"max=2000"`
}

// AffectedRoom describes a room whose allocation or state changed because of a command.
type AffectedRoom struct {
	RoomID     uuid.UUID `json:"roomId"`
	RoomNumber string    `json:"roomNumber"`
	Change     string    `json:"change"`
}

// CommandResult is returned by every reservation command.
type CommandResult struct {
	Reservation   *ReservationView `json:"reservation"`
	AffectedRooms []AffectedRoom   `json:"affectedRooms"`
}

func (m *Module) staffCreate(c *gin.Context) error {
	var in staffReservationInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	if (in.GuestID == nil) == (in.Guest == nil) {
		return httpx.Invalid(httpx.Field("guest", "required", "provide exactly one of guest or guestId"))
	}
	if in.Discount != nil {
		if !p.Can(auth.PermDiscountsApply) {
			return httpx.Forbidden("missing permission " + auth.PermDiscountsApply)
		}
		if in.Discount.Kind == "percent" && in.Discount.Value > 10000 {
			return httpx.Invalid(httpx.Field("discount.value", "range", "percent discounts are basis points up to 10000"))
		}
	}
	adults, children := 0, 0
	for _, l := range in.Lines {
		adults, children = adults+l.Adults, children+l.Children
	}
	arrival, departure, err := m.validateStay(prop, in.Arrival, in.Departure, adults, children)
	if err != nil {
		return err
	}
	now := m.Clock.Now()
	var res *CommandResult
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := ExpireHolds(ctx, tx, prop.ID, now); err != nil {
			return err
		}
		types, _, err := loadRoomTypes(ctx, tx, prop.ID)
		if err != nil {
			return err
		}
		var lines []QuoteLine
		var reqs []LineRequest
		for i, l := range in.Lines {
			field := fmt.Sprintf("lines[%d]", i)
			rt, ok := types[l.RoomTypeID]
			if !ok {
				return httpx.Invalid(httpx.Field(field+".roomTypeId", "not_found", "room type not found"))
			}
			if l.Adults > rt.MaxAdults || l.Children > rt.MaxChildren || l.Adults+l.Children > rt.MaxOccupancy {
				return httpx.Invalid(httpx.Field(field, "capacity", "party exceeds the room type's occupancy limits"))
			}
			base, planID, err := resolveRate(ctx, tx, rt, l.RatePlanID, false, field+".ratePlanId")
			if err != nil {
				return err
			}
			lines = append(lines, QuoteLine{LineNo: i + 1, RoomTypeID: rt.ID, RatePlanID: planID, Adults: l.Adults, Children: l.Children, BaseRate: base})
			reqs = append(reqs, LineRequest{LineNo: i + 1, RoomTypeID: rt.ID, RoomID: l.RoomID, Field: field})
		}
		rules, err := loadRules(ctx, tx, prop.ID, arrival, departure)
		if err != nil {
			return err
		}
		var disc *Discount
		if in.Discount != nil {
			disc = &Discount{Kind: in.Discount.Kind, Value: in.Discount.Value, Reason: in.Discount.Reason}
		}
		priced, totals := PriceLines(lines, arrival, departure, rules, disc, prop.TaxRateBps)
		rooms, err := AllocateRooms(ctx, tx, prop.ID, reqs, arrival, departure)
		if err != nil {
			return err
		}
		var primary uuid.UUID
		if in.GuestID != nil {
			if err := tx.QueryRow(ctx, `SELECT id FROM guests WHERE id = $1`, *in.GuestID).Scan(&primary); err != nil {
				if db.IsNoRows(err) {
					return httpx.Invalid(httpx.Field("guestId", "not_found", "guest not found"))
				}
				return err
			}
		} else if primary, err = upsertGuest(ctx, tx, p.TenantID, prop.ID, *in.Guest); err != nil {
			return err
		}
		created, err := insertReservation(ctx, tx, newReservation{Prop: prop, TenantID: p.TenantID, Source: in.Source, Arrival: arrival,
			Departure: departure, Adults: adults, Children: children, Lines: priced, Totals: totals, Discount: disc,
			PrimaryGuest: primary, ExtraGuests: in.AdditionalGuests, Notes: in.Notes, Actor: &p.IdentityID, Rooms: rooms})
		if err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "reservation.created", TargetType: "reservation", TargetID: created.ID.String(), RequestID: httpx.RequestID(c),
			Reason: discountReason(disc), Metadata: map[string]any{"source": in.Source, "bookingReference": created.Reference, "discount": disc}}); err != nil {
			return err
		}
		res = &CommandResult{}
		for _, l := range priced {
			r := rooms[l.LineNo]
			res.AffectedRooms = append(res.AffectedRooms, AffectedRoom{RoomID: r.ID, RoomNumber: r.Number, Change: "allocated"})
		}
		res.Reservation, err = loadReservation(ctx, tx, prop.ID, created.ID)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusCreated, res)
	return nil
}

func discountReason(d *Discount) string {
	if d == nil {
		return ""
	}
	return d.Reason
}

// ReservationSummary is a list row.
type ReservationSummary struct {
	ID               uuid.UUID `json:"id"`
	BookingReference string    `json:"bookingReference"`
	Source           string    `json:"source"`
	Status           string    `json:"status"`
	PaymentStatus    string    `json:"paymentStatus"`
	Arrival          string    `json:"arrival"`
	Departure        string    `json:"departure"`
	GuestID          uuid.UUID `json:"guestId"`
	GuestName        string    `json:"guestName"`
	GuestEmail       *string   `json:"guestEmail"`
	RoomCount        int       `json:"roomCount"`
	RoomNumbers      []string  `json:"roomNumbers"`
	GrandTotal       any       `json:"grandTotal"`
	CreatedAt        time.Time `json:"createdAt"`
}

type resCursor struct {
	Date string    `json:"d"`
	ID   uuid.UUID `json:"id"`
}

// listReservations supports status, date-range, guest, and free-text filters, sorted by arrival
// (or departure, or creation) with stable id tie-breaking.
func (m *Module) listReservations(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	sortBy, err := httpx.QueryEnum(c, "sort", "arrival", "-arrival", "departure", "-departure")
	if err != nil {
		return err
	}
	if sortBy == "" {
		sortBy = "arrival"
	}
	var statuses []string
	if s := c.Query("status"); s != "" {
		for _, st := range strings.Split(s, ",") {
			switch st {
			case StatusConfirmed, StatusCheckedIn, StatusCheckedOut, StatusCancelled, StatusNoShow:
				statuses = append(statuses, st)
			default:
				return httpx.Invalid(httpx.Field("status", "oneof", "unknown status "+st))
			}
		}
	}
	var dateFilters [4]*time.Time
	for i, name := range []string{"arrivalFrom", "arrivalTo", "departureFrom", "departureTo"} {
		d, ok, err := httpx.QueryDate(c, name, false)
		if err != nil {
			return err
		}
		if ok {
			dd := d
			dateFilters[i] = &dd
		}
	}
	guestID, err := httpx.QueryUUID(c, "guestId")
	if err != nil {
		return err
	}
	inHouseOn, hasInHouse, err := httpx.QueryDate(c, "inHouseOn", false)
	if err != nil {
		return err
	}
	var inHouse *time.Time
	if hasInHouse {
		inHouse = &inHouseOn
	}
	var cur resCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	col, dir, cmp := "r.arrival", "ASC", ">"
	switch sortBy {
	case "-arrival":
		dir, cmp = "DESC", "<"
	case "departure":
		col = "r.departure"
	case "-departure":
		col, dir, cmp = "r.departure", "DESC", "<"
	}
	q := strings.TrimSpace(c.Query("q"))
	var items []ReservationSummary
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.booking_reference, r.source, r.status, r.payment_status, to_char(r.arrival, 'YYYY-MM-DD'),
			       to_char(r.departure, 'YYYY-MM-DD'), g.id, g.first_name || ' ' || g.last_name, g.email,
			       (SELECT count(*) FROM reservation_lines l WHERE l.reservation_id = r.id AND l.status = 'active')::int,
			       coalesce((SELECT array_agg(DISTINCT rm.number) FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
			                 WHERE a.reservation_id = r.id AND a.status IN ('confirmed', 'in_house')), '{}'),
			       jsonb_build_object('amountMinor', r.grand_total_minor, 'currency', r.currency), r.created_at
			FROM reservations r JOIN guests g ON g.id = r.primary_guest_id
			WHERE r.property_id = $1
			  AND (cardinality($2::text[]) = 0 OR r.status = ANY($2))
			  AND ($3::date IS NULL OR r.arrival >= $3) AND ($4::date IS NULL OR r.arrival <= $4)
			  AND ($5::date IS NULL OR r.departure >= $5) AND ($6::date IS NULL OR r.departure <= $6)
			  AND ($7::uuid IS NULL OR EXISTS (SELECT 1 FROM reservation_guests rg WHERE rg.reservation_id = r.id AND rg.guest_id = $7))
			  AND ($8::date IS NULL OR (r.arrival <= $8 AND r.departure > $8 AND r.status = 'checked_in'))
			  AND ($9 = '' OR r.booking_reference ILIKE '%' || $9 || '%' OR g.last_name ILIKE $9 || '%'
			       OR g.first_name ILIKE $9 || '%' OR g.email_normalized = lower($9))
			  AND ($10::boolean = false OR (`+col+`, r.id) `+cmp+` ($11::date, $12::uuid))
			ORDER BY `+col+` `+dir+`, r.id `+dir+` LIMIT $13`,
			prop.ID, statuses, dateFilters[0], dateFilters[1], dateFilters[2], dateFilters[3], guestID, inHouse, q,
			has, nilIfEmpty(cur.Date), cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReservationSummary])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(r ReservationSummary) any {
		d := r.Arrival
		if strings.Contains(sortBy, "departure") {
			d = r.Departure
		}
		return resCursor{Date: d, ID: r.ID}
	}))
	return nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (m *Module) getReservation(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "reservationId", "reservation")
	if err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var v *ReservationView
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		v, err = loadReservation(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, v)
	return nil
}

type reservationPatch struct {
	Notes          *string    `json:"notes" binding:"omitempty,max=2000"`
	PrimaryGuestID *uuid.UUID `json:"primaryGuestId"`
	Version        *int       `json:"version"`
}

// patchReservation edits non-inventory fields. Inventory changes use explicit commands.
func (m *Module) patchReservation(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "reservationId", "reservation")
	if err != nil {
		return err
	}
	var in reservationPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var v *ReservationView
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var version int
		if err := tx.QueryRow(ctx, `SELECT version FROM reservations WHERE id = $1 AND property_id = $2 FOR UPDATE`, id, prop.ID).Scan(&version); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("reservation")
			}
			return err
		}
		if in.Version != nil && *in.Version != version {
			return httpx.Conflict("version_conflict", "the reservation was changed by someone else; reload and retry").With("currentVersion", version)
		}
		if in.PrimaryGuestID != nil {
			tag, err := tx.Exec(ctx, `UPDATE reservation_guests SET is_primary = (guest_id = $2) WHERE reservation_id = $1`, id, *in.PrimaryGuestID)
			if err != nil {
				return err
			}
			var linked bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reservation_guests WHERE reservation_id = $1 AND guest_id = $2)`, id, *in.PrimaryGuestID).Scan(&linked); err != nil {
				return err
			}
			if !linked || tag.RowsAffected() == 0 {
				return httpx.Invalid(httpx.Field("primaryGuestId", "not_linked", "guest is not on this reservation"))
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE reservations SET notes = coalesce($2, notes), primary_guest_id = coalesce($3, primary_guest_id),
			updated_at = now(), version = version + 1 WHERE id = $1`, id, in.Notes, in.PrimaryGuestID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "reservation.updated", TargetType: "reservation", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		v, err = loadReservation(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, v)
	return nil
}

// staffAvailability shows sellable counts and prices (including non-public rate plans) for staff.
func (m *Module) staffAvailability(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	adults, err := httpx.QueryInt(c, "adults", 1, 1, 40)
	if err != nil {
		return err
	}
	children, err := httpx.QueryInt(c, "children", 0, 0, 40)
	if err != nil {
		return err
	}
	arrival, err1 := dates.Parse(c.Query("arrival"))
	departure, err2 := dates.Parse(c.Query("departure"))
	if err1 != nil || err2 != nil || dates.ValidateStay(arrival, departure, MaxNights) != nil {
		return httpx.Invalid(httpx.Field("departure", "range", "arrival and departure must be valid dates, at most 30 nights apart"))
	}
	a, err := m.availability(c.Request.Context(), p.Scope(), prop, arrival, departure, adults, children, false)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, a)
	return nil
}
