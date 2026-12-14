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
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

type staffGuestInput struct {
	GuestID   *uuid.UUID `json:"guestId"`
	FirstName string     `json:"firstName" binding:"required_without=GuestID,omitempty,min=1,max=100"`
	LastName  string     `json:"lastName" binding:"required_without=GuestID,omitempty,min=1,max=100"`
	Email     string     `json:"email" binding:"omitempty,email,max=320"`
	Phone     *string    `json:"phone" binding:"omitempty,max=40"`
}

type staffRoomLine struct {
	RoomTypeID uuid.UUID  `json:"roomTypeId" binding:"required"`
	RoomID     *uuid.UUID `json:"roomId"`
	Quantity   int        `json:"quantity" binding:"required,min=1,max=10"`
	RatePlanID *uuid.UUID `json:"ratePlanId"`
}

type staffReservationInput struct {
	Source             string          `json:"source" binding:"required,oneof=walk_in phone corporate other direct_web"`
	Arrival            string          `json:"arrival" binding:"required,date"`
	Departure          string          `json:"departure" binding:"required,date"`
	Adults             int             `json:"adults" binding:"required,min=1,max=40"`
	Children           int             `json:"children" binding:"min=0,max=40"`
	PrimaryGuest       staffGuestInput `json:"primaryGuest" binding:"required"`
	AdditionalGuestIDs []uuid.UUID     `json:"additionalGuestIds" binding:"max=40"`
	RoomLines          []staffRoomLine `json:"roomLines" binding:"required,min=1,max=10,dive"`
	DiscountMinor      *int64          `json:"discountMinor" binding:"omitempty,gt=0,lte=9007199254740991"`
	DiscountPercent    *float64        `json:"discountPercent" binding:"omitempty,gt=0,lte=100"`
	DiscountReason     string          `json:"discountReason" binding:"max=300"`
	SpecialRequests    string          `json:"specialRequests" binding:"max=2000"`
}

// AffectedRoom describes a room whose allocation or state changed because of a command.
type AffectedRoom struct {
	RoomID     uuid.UUID `json:"roomId"`
	RoomNumber string    `json:"roomNumber"`
	Change     string    `json:"change"`
}

func (m *Module) staffCreate(c *gin.Context) error {
	var in staffReservationInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var disc *Discount
	if in.DiscountMinor != nil || in.DiscountPercent != nil {
		if !p.Can(auth.PermDiscountsApply) {
			return httpx.Forbidden("missing permission " + auth.PermDiscountsApply)
		}
		if in.DiscountMinor != nil && in.DiscountPercent != nil {
			return httpx.Invalid(httpx.Field("discountPercent", "exclusive", "use either discountMinor or discountPercent"))
		}
		reason := in.DiscountReason
		if reason == "" {
			reason = "staff discount"
		}
		if in.DiscountMinor != nil {
			disc = &Discount{Kind: "amount", Value: *in.DiscountMinor, Reason: reason}
		} else {
			disc = &Discount{Kind: "percent", Value: int64(*in.DiscountPercent*100 + 0.5), Reason: reason}
		}
	}
	rooms := 0
	for i, l := range in.RoomLines {
		rooms += l.Quantity
		if l.RoomID != nil && l.Quantity != 1 {
			return httpx.Invalid(httpx.Field(fmt.Sprintf("roomLines[%d].quantity", i), "single_room", "must be 1 when roomId is set"))
		}
	}
	if rooms > MaxRoomsPerStay {
		return httpx.Invalid(httpx.Field("roomLines", "max", fmt.Sprintf("at most %d rooms per reservation", MaxRoomsPerStay)))
	}
	arrival, departure, err := m.validateStay(prop, in.Arrival, in.Departure, in.Adults, in.Children)
	if err != nil {
		return err
	}
	now := m.Clock.Now()
	var res *ReservationDetail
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
		for i, l := range in.RoomLines {
			field := fmt.Sprintf("roomLines[%d]", i)
			rt, ok := types[l.RoomTypeID]
			if !ok {
				return httpx.Invalid(httpx.Field(field+".roomTypeId", "not_found", "room type not found"))
			}
			base, planID, err := resolveRate(ctx, tx, rt, l.RatePlanID, false, field+".ratePlanId")
			if err != nil {
				return err
			}
			for q := 0; q < l.Quantity; q++ {
				n := len(lines) + 1
				lines = append(lines, QuoteLine{LineNo: n, RoomTypeID: rt.ID, RatePlanID: planID, BaseRate: base})
				reqs = append(reqs, LineRequest{LineNo: n, RoomTypeID: rt.ID, RoomID: l.RoomID, Field: field})
			}
		}
		if err := distributeParty(lines, types, in.Adults, in.Children); err != nil {
			return err
		}
		rules, err := loadRules(ctx, tx, prop.ID, arrival, departure)
		if err != nil {
			return err
		}
		pol, err := policy.Resolve(ctx, tx, prop, now)
		if err != nil {
			return err
		}
		priced, totals := PriceLines(lines, arrival, departure, rules, disc, pol.Rules.Tax)
		allocated, err := AllocateRooms(ctx, tx, prop.ID, reqs, arrival, departure)
		if err != nil {
			return err
		}
		primary, err := m.resolveStaffGuest(ctx, tx, p.TenantID, prop.ID, in.PrimaryGuest)
		if err != nil {
			return err
		}
		for i, gid := range in.AdditionalGuestIDs {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM guests g WHERE g.id = $2 AND `+guestVisible+`)`, prop.ID, gid).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return httpx.Invalid(httpx.Field(fmt.Sprintf("additionalGuestIds[%d]", i), "not_found", "guest not found"))
			}
		}
		created, err := insertReservation(ctx, tx, newReservation{Prop: prop, TenantID: p.TenantID, Source: in.Source, Arrival: arrival,
			Departure: departure, Adults: in.Adults, Children: in.Children, Lines: priced, Totals: totals, Discount: disc,
			PrimaryGuest: primary, ExtraGuests: in.AdditionalGuestIDs, Notes: in.SpecialRequests, Actor: &p.IdentityID, Rooms: allocated,
			Policy: pol})
		if err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "reservation.created", TargetType: "reservation", TargetID: created.ID.String(), RequestID: httpx.RequestID(c),
			Reason: discountReason(disc), Metadata: map[string]any{"source": in.Source, "bookingReference": created.Reference, "discount": disc,
				"policyVersionId": pol.ID}}); err != nil {
			return err
		}
		res, err = loadReservation(ctx, tx, prop.ID, created.ID)
		if err == nil {
			for _, l := range priced {
				r := allocated[l.LineNo]
				res.AffectedRooms = append(res.AffectedRooms, AffectedRoom{RoomID: r.ID, RoomNumber: r.Number, Change: "allocated"})
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusCreated, res)
	return nil
}

// resolveStaffGuest uses an existing guest (by guestId) or finds/creates one from the details.
func (m *Module) resolveStaffGuest(ctx context.Context, tx pgx.Tx, tenantID, propertyID uuid.UUID, g staffGuestInput) (uuid.UUID, error) {
	if g.GuestID != nil {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT g.id FROM guests g WHERE g.id = $2 AND `+guestVisible, propertyID, *g.GuestID).Scan(&id)
		if db.IsNoRows(err) {
			return uuid.Nil, httpx.Invalid(httpx.Field("primaryGuest.guestId", "not_found", "guest not found"))
		}
		return id, err
	}
	in := GuestInput{FirstName: g.FirstName, LastName: g.LastName, Phone: g.Phone}
	if g.Email != "" {
		e := g.Email
		in.Email = &e
	}
	return upsertGuest(ctx, tx, tenantID, propertyID, in, matchVisible)
}

func discountReason(d *Discount) string {
	if d == nil {
		return ""
	}
	return d.Reason
}

type resCursor struct {
	Date string    `json:"d"`
	ID   uuid.UUID `json:"id"`
}

// listReservations supports status (comma-separated), date-range, guest, in-house, and free-text
// filters, sorted by arrival or departure (ascending or descending) with id tie-breaking.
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
	statuses := []string{}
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
	var dateFilters [5]*time.Time
	for i, name := range []string{"arrivalFrom", "arrivalTo", "departureFrom", "departureTo", "inHouseOn"} {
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
		rows, err := tx.Query(ctx, `SELECT `+summaryCols+`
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
			prop.ID, statuses, dateFilters[0], dateFilters[1], dateFilters[2], dateFilters[3], guestID, dateFilters[4], q,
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
		return resCursor{Date: d, ID: r.ReservationID}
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
	var v *ReservationDetail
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
