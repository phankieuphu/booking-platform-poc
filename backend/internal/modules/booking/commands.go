package booking

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/property"
	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// cmdCtx is the locked state a reservation command works on.
type cmdCtx struct {
	tx        pgx.Tx
	p         *auth.Principal
	prop      *auth.Property
	id        uuid.UUID
	status    string
	arrival   time.Time
	departure time.Time
	discount  *Discount
	folioID   uuid.UUID
	now       time.Time
	today     time.Time
	affected  []AffectedRoom
}

// runCommand locks the reservation row and runs fn in one transaction, then audits the command and
// returns the updated reservation with affected rooms. Any error rolls back the whole command.
func (m *Module) runCommand(c *gin.Context, action, reason string, meta map[string]any, fn func(ctx context.Context, x *cmdCtx) error) error {
	id, err := httpx.PathUUID(c, "reservationId", "reservation")
	if err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	now := m.Clock.Now()
	var res CommandResult
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		x := &cmdCtx{tx: tx, p: p, prop: prop, id: id, now: now, today: prop.BusinessDate(now)}
		err := tx.QueryRow(ctx, `SELECT r.status, r.arrival, r.departure, r.discount, f.id FROM reservations r JOIN folios f ON f.reservation_id = r.id
			WHERE r.id = $1 AND r.property_id = $2 FOR UPDATE OF r`, id, prop.ID).Scan(&x.status, &x.arrival, &x.departure, &x.discount, &x.folioID)
		if db.IsNoRows(err) {
			return httpx.NotFound("reservation")
		}
		if err != nil {
			return err
		}
		if _, err := ExpireHolds(ctx, tx, prop.ID, now); err != nil {
			return err
		}
		if err := fn(ctx, x); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE reservations SET updated_at = now(), version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: action,
			TargetType: "reservation", TargetID: id.String(), Reason: reason, RequestID: httpx.RequestID(c), Metadata: meta}); err != nil {
			return err
		}
		res.AffectedRooms = x.affected
		if res.AffectedRooms == nil {
			res.AffectedRooms = []AffectedRoom{}
		}
		res.Reservation, err = loadReservation(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusOK, res)
	return nil
}

type liveAlloc struct {
	ID       uuid.UUID
	RoomID   uuid.UUID
	Number   string
	LineID   uuid.UUID
	LineNo   int
	From, To time.Time
	Status   string
}

// liveAllocations returns the reservation's blocking allocation segments, locking them.
func liveAllocations(ctx context.Context, tx pgx.Tx, resID uuid.UUID) ([]liveAlloc, error) {
	rows, err := tx.Query(ctx, `SELECT a.id, a.room_id, r.number, a.reservation_line_id, a.line_no, lower(a.stay), upper(a.stay), a.status
		FROM room_allocations a JOIN rooms r ON r.id = a.room_id
		WHERE a.reservation_id = $1 AND a.status IN ('confirmed', 'in_house') ORDER BY a.line_no FOR UPDATE OF a`, resID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[liveAlloc])
}

func (x *cmdCtx) releaseAll(ctx context.Context, reason string) error {
	allocs, err := liveAllocations(ctx, x.tx, x.id)
	if err != nil {
		return err
	}
	for _, a := range allocs {
		if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = $2, updated_at = now() WHERE id = $1`, a.ID, reason); err != nil {
			return err
		}
		x.affected = append(x.affected, AffectedRoom{RoomID: a.RoomID, RoomNumber: a.Number, Change: "released"})
	}
	return nil
}

type reasonInput struct {
	Reason string `json:"reason" binding:"required,min=1,max=500"`
}

func (m *Module) cancel(c *gin.Context) error {
	var in reasonInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return m.runCommand(c, "reservation.cancelled", in.Reason, nil, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckCancel(x.status); err != nil {
			return err
		}
		if err := x.releaseAll(ctx, "cancelled"); err != nil {
			return err
		}
		// Future allocation is released and posted room charges are credited. Refunds of collected
		// money are a separate billing operation.
		if _, err := billing.CreditNights(ctx, x.tx, x.folioID, x.arrival, nil, "cancellation", x.today, &x.p.IdentityID); err != nil {
			return err
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservations SET status = 'cancelled', cancelled_at = $2, cancel_reason = $3 WHERE id = $1`,
			x.id, x.now, in.Reason); err != nil {
			return err
		}
		if err := billing.RefreshReservationPaymentStatus(ctx, x.tx, x.folioID); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, x.tx, x.p.TenantID, outbox.ReservationCancelled, "reservation", x.id, map[string]any{"reservationId": x.id})
		return err
	})
}

type checkInInput struct {
	AllowUnreadyRoom bool `json:"allowUnreadyRoom"`
}

func (m *Module) checkIn(c *gin.Context) error {
	var in checkInInput
	if c.Request.ContentLength != 0 {
		if err := httpx.BindJSON(c, &in); err != nil {
			return err
		}
	}
	return m.runCommand(c, "reservation.checked_in", "", nil, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckCheckIn(x.status, x.arrival, x.departure, x.today); err != nil {
			return err
		}
		allocs, err := liveAllocations(ctx, x.tx, x.id)
		if err != nil {
			return err
		}
		for _, a := range allocs {
			var hk string
			if err := x.tx.QueryRow(ctx, `SELECT housekeeping_status FROM rooms WHERE id = $1 FOR UPDATE`, a.RoomID).Scan(&hk); err != nil {
				return err
			}
			if hk != "clean" && hk != "inspected" && !in.AllowUnreadyRoom {
				return httpx.Conflict("ROOM_NOT_READY", "room "+a.Number+" is "+hk+"; transfer the guest or set allowUnreadyRoom").
					With("roomId", a.RoomID)
			}
			if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'in_house', updated_at = now() WHERE id = $1`, a.ID); err != nil {
				return err
			}
			if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, a.RoomID, "occupancy", "vacant", "occupied", "check-in", &x.p.IdentityID); err != nil {
				return err
			}
			x.affected = append(x.affected, AffectedRoom{RoomID: a.RoomID, RoomNumber: a.Number, Change: "occupied"})
		}
		_, err = x.tx.Exec(ctx, `UPDATE reservations SET status = 'checked_in', checked_in_at = $2 WHERE id = $1`, x.id, x.now)
		return err
	})
}

func (m *Module) checkOut(c *gin.Context) error {
	return m.runCommand(c, "reservation.checked_out", "", nil, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckCheckOut(x.status); err != nil {
			return err
		}
		allocs, err := liveAllocations(ctx, x.tx, x.id)
		if err != nil {
			return err
		}
		early := x.today.Before(x.departure)
		for _, a := range allocs {
			end := a.To
			if early {
				// A same-day departure still occupies the first night of the segment.
				end = maxDate(x.today, a.From.AddDate(0, 0, 1))
			}
			if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'completed', stay = daterange(lower(stay), $2::date), updated_at = now()
				WHERE id = $1`, a.ID, end); err != nil {
				return err
			}
			if _, err := x.tx.Exec(ctx, `UPDATE rooms SET housekeeping_status = 'cleaning' WHERE id = $1`, a.RoomID); err != nil {
				return err
			}
			if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, a.RoomID, "occupancy", "occupied", "vacant", "check-out", &x.p.IdentityID); err != nil {
				return err
			}
			if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, a.RoomID, "housekeeping", "", "cleaning", "check-out", &x.p.IdentityID); err != nil {
				return err
			}
			if early && end.Before(a.To) {
				lineID := a.LineID
				if _, err := billing.CreditNights(ctx, x.tx, x.folioID, end, &lineID, "early_departure", x.today, &x.p.IdentityID); err != nil {
					return err
				}
			}
			x.affected = append(x.affected, AffectedRoom{RoomID: a.RoomID, RoomNumber: a.Number, Change: "vacated_cleaning"})
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservations SET status = 'checked_out', checked_out_at = $2 WHERE id = $1`, x.id, x.now); err != nil {
			return err
		}
		return billing.RefreshReservationPaymentStatus(ctx, x.tx, x.folioID)
	})
}

func maxDate(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (m *Module) noShow(c *gin.Context) error {
	var in reasonInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return m.runCommand(c, "reservation.no_show", in.Reason, nil, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckNoShow(x.status, x.arrival, x.now, x.prop.Location, x.prop.NoShowCutoff); err != nil {
			return err
		}
		if err := x.releaseAll(ctx, "no_show"); err != nil {
			return err
		}
		// POC policy: the first night is retained as the no-show charge; later nights are credited.
		if _, err := billing.CreditNights(ctx, x.tx, x.folioID, x.arrival.AddDate(0, 0, 1), nil, "no_show", x.today, &x.p.IdentityID); err != nil {
			return err
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservations SET status = 'no_show', no_show_at = $2 WHERE id = $1`, x.id, x.now); err != nil {
			return err
		}
		return billing.RefreshReservationPaymentStatus(ctx, x.tx, x.folioID)
	})
}

type transferInput struct {
	LineID   uuid.UUID `json:"lineId" binding:"required"`
	ToRoomID uuid.UUID `json:"toRoomId" binding:"required"`
	Reason   string    `json:"reason" binding:"required,min=1,max=500"`
	Reprice  bool      `json:"reprice"`
}

// transfer moves one room line to another room. For an in-house stay the current segment ends
// today and a new segment starts today; otherwise the whole allocation moves. Prices are kept
// unless reprice is true, in which case the remaining nights are repriced for the new room type.
func (m *Module) transfer(c *gin.Context) error {
	var in transferInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	meta := map[string]any{"lineId": in.LineID, "toRoomId": in.ToRoomID, "reprice": in.Reprice}
	return m.runCommand(c, "reservation.transferred", in.Reason, meta, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckTransfer(x.status, x.departure, x.today); err != nil {
			return err
		}
		allocs, err := liveAllocations(ctx, x.tx, x.id)
		if err != nil {
			return err
		}
		var cur *liveAlloc
		for i := range allocs {
			if allocs[i].LineID == in.LineID {
				cur = &allocs[i]
			}
		}
		if cur == nil {
			return httpx.Invalid(httpx.Field("lineId", "not_found", "no active room allocation for that line"))
		}
		if cur.RoomID == in.ToRoomID {
			return httpx.Invalid(httpx.Field("toRoomId", "same_room", "the guest is already in that room"))
		}
		var toType uuid.UUID
		var toNumber, hk string
		var active bool
		// Lock both rooms in id order, the same order every allocation writer uses.
		if _, err := x.tx.Exec(ctx, `SELECT id FROM rooms WHERE id = ANY($1) ORDER BY id FOR UPDATE`, []uuid.UUID{cur.RoomID, in.ToRoomID}); err != nil {
			return err
		}
		if err := x.tx.QueryRow(ctx, `SELECT room_type_id, number, housekeeping_status, is_active FROM rooms WHERE id = $1 AND property_id = $2`,
			in.ToRoomID, x.prop.ID).Scan(&toType, &toNumber, &hk, &active); err != nil {
			if db.IsNoRows(err) {
				return httpx.Invalid(httpx.Field("toRoomId", "not_found", "room not found"))
			}
			return err
		}
		if !active {
			return httpx.Conflict(httpx.CodeInventory, "room "+toNumber+" is not in service")
		}
		start := cur.From
		if cur.Status == "in_house" && x.today.After(cur.From) {
			start = x.today
		}
		var blocked bool
		if err := x.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_blocks WHERE room_id = $1 AND status = 'active' AND during && daterange($2::date, $3::date))`,
			in.ToRoomID, start, cur.To).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return httpx.Conflict(httpx.CodeInventory, "room "+toNumber+" is blocked for part of the stay")
		}
		if start.Equal(cur.From) {
			if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = 'transferred', updated_at = now() WHERE id = $1`, cur.ID); err != nil {
				return err
			}
		} else if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'completed', stay = daterange(lower(stay), $2::date), updated_at = now()
			WHERE id = $1`, cur.ID, start); err != nil {
			return err
		}
		// The exclusion constraint rejects the insert if the target room is taken.
		if _, err := InsertAllocation(ctx, x.tx, Allocation{TenantID: x.p.TenantID, PropertyID: x.prop.ID, RoomID: in.ToRoomID, ReservationID: &x.id,
			LineID: &cur.LineID, LineNo: cur.LineNo, From: start, To: cur.To, Status: cur.Status}); err != nil {
			return err
		}
		if cur.Status == "in_house" {
			if _, err := x.tx.Exec(ctx, `UPDATE rooms SET housekeeping_status = 'cleaning' WHERE id = $1`, cur.RoomID); err != nil {
				return err
			}
			if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, cur.RoomID, "occupancy", "occupied", "vacant", "transfer out", &x.p.IdentityID); err != nil {
				return err
			}
			if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, in.ToRoomID, "occupancy", "vacant", "occupied", "transfer in", &x.p.IdentityID); err != nil {
				return err
			}
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservation_lines SET room_type_id = $2 WHERE id = $1`, cur.LineID, toType); err != nil {
			return err
		}
		x.affected = append(x.affected, AffectedRoom{RoomID: cur.RoomID, RoomNumber: cur.Number, Change: "transferred_out"},
			AffectedRoom{RoomID: in.ToRoomID, RoomNumber: toNumber, Change: "transferred_in"})
		if in.Reprice {
			if err := m.rewriteNights(ctx, x, cur.LineID, cur.LineNo, toType, dates.Nights(x.arrival, x.departure),
				dates.Nights(start, cur.To), "reprice"); err != nil {
				return err
			}
		}
		return nil
	})
}

type changeDatesInput struct {
	Arrival   string `json:"arrival" binding:"required,date"`
	Departure string `json:"departure" binding:"required,date"`
	Reprice   bool   `json:"reprice"`
	Reason    string `json:"reason" binding:"required,min=1,max=500"`
}

// changeDates moves or resizes the stay atomically. Allocations are released and re-acquired in
// the same transaction (keeping the same rooms when possible; in-house guests keep their room), so
// if replacement inventory is unavailable the whole change rolls back. Nights present in both the
// old and new stay keep their confirmed price unless reprice is true.
func (m *Module) changeDates(c *gin.Context) error {
	var in changeDatesInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	newArr, _ := dates.Parse(in.Arrival)
	newDep, _ := dates.Parse(in.Departure)
	if err := dates.ValidateStay(newArr, newDep, MaxNights); err != nil {
		return httpx.Invalid(httpx.Field("departure", "range", err.Error()))
	}
	meta := map[string]any{"arrival": in.Arrival, "departure": in.Departure, "reprice": in.Reprice}
	return m.runCommand(c, "reservation.dates_changed", in.Reason, meta, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckDateChange(x.status, x.arrival, newArr, newDep, x.today); err != nil {
			return err
		}
		meta["previousArrival"], meta["previousDeparture"] = dates.Format(x.arrival), dates.Format(x.departure)
		allocs, err := liveAllocations(ctx, x.tx, x.id)
		if err != nil {
			return err
		}
		var reqs []LineRequest
		segStart := map[int]time.Time{}
		for _, a := range allocs {
			if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = 'date_change', updated_at = now() WHERE id = $1`, a.ID); err != nil {
				return err
			}
			var typeID uuid.UUID
			if err := x.tx.QueryRow(ctx, `SELECT room_type_id FROM reservation_lines WHERE id = $1`, a.LineID).Scan(&typeID); err != nil {
				return err
			}
			roomID := a.RoomID
			req := LineRequest{LineNo: a.LineNo, RoomTypeID: typeID, Field: "lines"}
			if a.Status == "in_house" {
				req.RoomID = &roomID // in-house guests stay in their room
				segStart[a.LineNo] = a.From
			} else {
				req.Preferred = &roomID
				segStart[a.LineNo] = newArr
			}
			reqs = append(reqs, req)
		}
		// For in-house stays only the current segment is re-acquired, from its start.
		allocFrom := newArr
		for _, s := range segStart {
			if s.After(allocFrom) {
				allocFrom = s
			}
		}
		rooms, err := AllocateRooms(ctx, x.tx, x.prop.ID, reqs, allocFrom, newDep)
		if err != nil {
			return err
		}
		for _, a := range allocs {
			ref := rooms[a.LineNo]
			lineID := a.LineID
			if _, err := InsertAllocation(ctx, x.tx, Allocation{TenantID: x.p.TenantID, PropertyID: x.prop.ID, RoomID: ref.ID, ReservationID: &x.id,
				LineID: &lineID, LineNo: a.LineNo, From: segStart[a.LineNo], To: newDep, Status: a.Status}); err != nil {
				return err
			}
			change := "kept"
			if ref.ID != a.RoomID {
				change = "reassigned"
				x.affected = append(x.affected, AffectedRoom{RoomID: a.RoomID, RoomNumber: a.Number, Change: "released"})
			}
			x.affected = append(x.affected, AffectedRoom{RoomID: ref.ID, RoomNumber: ref.Number, Change: change})
			var typeID uuid.UUID
			if err := x.tx.QueryRow(ctx, `SELECT room_type_id FROM reservation_lines WHERE id = $1`, a.LineID).Scan(&typeID); err != nil {
				return err
			}
			newNights := dates.Nights(newArr, newDep)
			var reprice []time.Time
			if in.Reprice {
				reprice = newNights
			}
			if err := m.rewriteNights(ctx, x, a.LineID, a.LineNo, typeID, newNights, reprice, "reprice"); err != nil {
				return err
			}
		}
		_, err = x.tx.Exec(ctx, `UPDATE reservations SET arrival = $2, departure = $3 WHERE id = $1`, x.id, newArr, newDep)
		return err
	})
}

type priceRow struct {
	ID       uuid.UUID
	Night    time.Time
	Revision int
}

// rewriteNights makes a line's current nightly prices cover exactly stayNights. Nights no longer
// in the stay, and nights listed in reprice, are superseded and their charges credited; nights
// that are new or repriced are priced now and posted. Superseded snapshots are retained.
func (m *Module) rewriteNights(ctx context.Context, x *cmdCtx, lineID uuid.UUID, lineNo int, roomTypeID uuid.UUID, stayNights, reprice []time.Time, creditKind string) error {
	rows, err := x.tx.Query(ctx, `SELECT id, night, revision FROM nightly_prices WHERE reservation_line_id = $1 AND superseded_at IS NULL`, lineID)
	if err != nil {
		return err
	}
	current, err := pgx.CollectRows(rows, pgx.RowToStructByPos[priceRow])
	if err != nil {
		return err
	}
	want, redo := map[time.Time]bool{}, map[time.Time]bool{}
	for _, n := range stayNights {
		want[n] = true
	}
	for _, n := range reprice {
		redo[n] = true
	}
	have := map[time.Time]bool{}
	var drop []uuid.UUID
	maxRev := 1
	for _, r := range current {
		maxRev = max(maxRev, r.Revision)
		if !want[r.Night] || redo[r.Night] {
			drop = append(drop, r.ID)
		} else {
			have[r.Night] = true
		}
	}
	var add []time.Time
	for _, n := range stayNights {
		if !have[n] {
			add = append(add, n)
		}
	}
	if len(drop) > 0 {
		if _, err := x.tx.Exec(ctx, `UPDATE nightly_prices SET superseded_at = $2 WHERE id = ANY($1)`, drop, x.now); err != nil {
			return err
		}
		kind := creditKind
		if len(reprice) == 0 {
			kind = "adjustment"
		}
		if _, err := billing.CreditPrices(ctx, x.tx, x.folioID, drop, kind, x.today, &x.p.IdentityID); err != nil {
			return err
		}
	}
	if len(add) > 0 {
		types, _, err := loadRoomTypes(ctx, x.tx, x.prop.ID)
		if err != nil {
			return err
		}
		var planID *uuid.UUID
		if err := x.tx.QueryRow(ctx, `SELECT rate_plan_id FROM reservation_lines WHERE id = $1`, lineID).Scan(&planID); err != nil {
			return err
		}
		// Keep the line's rate plan when it applies to the (possibly new) room type.
		base, plan, err := resolveRate(ctx, x.tx, types[roomTypeID], nil, false, "")
		if err != nil {
			return err
		}
		if planID != nil {
			var rate int64
			if e := x.tx.QueryRow(ctx, `SELECT nightly_rate_minor FROM rate_plans WHERE id = $1 AND room_type_id = $2`, *planID, roomTypeID).Scan(&rate); e == nil {
				base, plan = rate, planID
			}
		}
		first, last := add[0], add[len(add)-1].AddDate(0, 0, 1)
		rules, err := loadRules(ctx, x.tx, x.prop.ID, first, last)
		if err != nil {
			return err
		}
		var nights []Night
		for _, d := range add {
			rate, src := NightlyRate(base, d, roomTypeID, rules)
			nights = append(nights, Night{Date: d, RateMinor: rate, Source: src})
		}
		line := []QuoteLine{{LineNo: lineNo, RoomTypeID: roomTypeID, RatePlanID: plan, Nights: nights}}
		// Percent discounts carry over to new nights; fixed-amount discounts applied at booking do not.
		if x.discount != nil && x.discount.Kind == "percent" {
			applyDiscount(line, x.discount)
		}
		for j := range line[0].Nights {
			n := &line[0].Nights[j]
			n.TaxMinor = money.ApplyBps(n.RateMinor-n.DiscountMinor, x.prop.TaxRateBps)
		}
		charges, err := insertNightlyPrices(ctx, x.tx, x.p.TenantID, x.prop, x.id, lineID, line[0], maxRev+1)
		if err != nil {
			return err
		}
		if err := billing.PostNightCharges(ctx, x.tx, x.p.TenantID, x.prop.ID, x.folioID, x.prop.Currency, charges, &x.p.IdentityID); err != nil {
			return err
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservation_lines SET rate_plan_id = $2 WHERE id = $1`, lineID, plan); err != nil {
			return err
		}
	}
	if err := recomputeTotals(ctx, x.tx, x.id); err != nil {
		return err
	}
	return billing.RefreshReservationPaymentStatus(ctx, x.tx, x.folioID)
}
