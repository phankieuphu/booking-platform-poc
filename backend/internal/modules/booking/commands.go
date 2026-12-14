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
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/property"
	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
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
	// policyVersionID is the reservation's pinned policy version; pol caches its effective rules.
	policyVersionID uuid.UUID
	pol             *policy.Version
}

func (x *cmdCtx) state() resState {
	return resState{ID: x.id, Status: x.status, Arrival: x.arrival, Departure: x.departure, FolioID: x.folioID, PolicyVersionID: x.policyVersionID}
}

// policy returns the reservation's pinned policy version (the legacy version reads live settings).
func (x *cmdCtx) policy(ctx context.Context) (*policy.Version, error) {
	if x.pol == nil {
		v, err := policy.PinnedRules(ctx, x.tx, x.prop, x.policyVersionID)
		if err != nil {
			return nil, err
		}
		x.pol = v
	}
	return x.pol, nil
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
	var res *ReservationDetail
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		x := &cmdCtx{tx: tx, p: p, prop: prop, id: id, now: now, today: prop.BusinessDate(now)}
		err := tx.QueryRow(ctx, `SELECT r.status, r.arrival, r.departure, r.discount, f.id, r.policy_version_id FROM reservations r
			JOIN folios f ON f.reservation_id = r.id WHERE r.id = $1 AND r.property_id = $2 FOR UPDATE OF r`, id, prop.ID).
			Scan(&x.status, &x.arrival, &x.departure, &x.discount, &x.folioID, &x.policyVersionID)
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
		res, err = loadReservation(ctx, tx, prop.ID, id)
		if err == nil {
			res.AffectedRooms = x.affected
			if res.AffectedRooms == nil {
				res.AffectedRooms = []AffectedRoom{}
			}
		}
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

// cancel applies the reservation's pinned cancellation policy (property-local cutoff, fee) in the
// command transaction: rooms are released, nights credited (except a retained first night), any
// fee charge posted, and the assessment recorded once. Refunds of collected money are a separate,
// idempotent billing operation.
func (m *Module) cancel(c *gin.Context) error {
	var in policyCommandInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	meta := map[string]any{}
	return m.runCommand(c, "reservation.cancelled", in.Reason, meta, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckCancel(x.status); err != nil {
			return err
		}
		if err := x.releaseAll(ctx, "cancelled"); err != nil {
			return err
		}
		if err := settlePolicyCommand(ctx, x, ActionCancel, in, meta); err != nil {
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
	RoomID           *uuid.UUID `json:"roomId"`
	Reason           string     `json:"reason" binding:"max=500"`
	AllowUnreadyRoom bool       `json:"allowUnreadyRoom"`
}

func (m *Module) checkIn(c *gin.Context) error {
	var in checkInInput
	if c.Request.ContentLength != 0 {
		if err := httpx.BindJSON(c, &in); err != nil {
			return err
		}
	}
	return m.runCommand(c, "reservation.checked_in", in.Reason, map[string]any{"roomId": in.RoomID}, func(ctx context.Context, x *cmdCtx) error {
		if err := CheckCheckIn(x.status, x.arrival, x.departure, x.today); err != nil {
			return err
		}
		allocs, err := liveAllocations(ctx, x.tx, x.id)
		if err != nil {
			return err
		}
		// An explicit room assigns the guest to it at check-in (single-room reservations only).
		if in.RoomID != nil {
			if len(allocs) != 1 {
				return httpx.Invalid(httpx.Field("roomId", "ambiguous", "roomId can only be given for single-room reservations; use transfer"))
			}
			if allocs[0].RoomID != *in.RoomID {
				if _, err := m.moveSegment(ctx, x, &allocs[0], *in.RoomID, allocs[0].From, false, "check-in room assignment"); err != nil {
					return err
				}
				if allocs, err = liveAllocations(ctx, x.tx, x.id); err != nil {
					return err
				}
			}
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

type optionalReason struct {
	Reason string `json:"reason" binding:"max=500"`
}

func (m *Module) checkOut(c *gin.Context) error {
	var in optionalReason
	if c.Request.ContentLength != 0 {
		if err := httpx.BindJSON(c, &in); err != nil {
			return err
		}
	}
	return m.runCommand(c, "reservation.checked_out", in.Reason, nil, func(ctx context.Context, x *cmdCtx) error {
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

// noShow applies the reservation's pinned no-show policy: allowed from the policy's property-local
// earliest time on the arrival date (an authorised override may record it earlier on that date),
// releasing rooms and applying the fee (legacy: the first night is retained) exactly once.
func (m *Module) noShow(c *gin.Context) error {
	var in policyCommandInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	meta := map[string]any{}
	return m.runCommand(c, "reservation.no_show", in.Reason, meta, func(ctx context.Context, x *cmdCtx) error {
		if x.status != StatusConfirmed {
			return transitionErr(x.status, "mark as no-show")
		}
		if err := x.releaseAll(ctx, "no_show"); err != nil {
			return err
		}
		if err := settlePolicyCommand(ctx, x, ActionNoShow, in, meta); err != nil {
			return err
		}
		if _, err := x.tx.Exec(ctx, `UPDATE reservations SET status = 'no_show', no_show_at = $2 WHERE id = $1`, x.id, x.now); err != nil {
			return err
		}
		return billing.RefreshReservationPaymentStatus(ctx, x.tx, x.folioID)
	})
}

type transferInput struct {
	FromRoomID    *uuid.UUID `json:"fromRoomId"`
	LineID        *uuid.UUID `json:"lineId"`
	ToRoomID      uuid.UUID  `json:"toRoomId" binding:"required"`
	EffectiveDate *string    `json:"effectiveDate" binding:"omitempty,date"`
	Reprice       bool       `json:"reprice"`
	Reason        string     `json:"reason" binding:"required,min=1,max=500"`
}

// transfer moves one room line (identified by fromRoomId or lineId) to another room. For an
// in-house stay the current segment ends on the effective date (default today) and a new segment
// starts there; for an upcoming stay the effective date defaults to arrival, which moves the
// whole allocation. Prices are kept unless reprice is true, in which case the nights from the
// effective date are repriced for the new room type.
func (m *Module) transfer(c *gin.Context) error {
	var in transferInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.FromRoomID == nil && in.LineID == nil {
		return httpx.Invalid(httpx.Field("fromRoomId", "required", "is required"))
	}
	meta := map[string]any{"fromRoomId": in.FromRoomID, "lineId": in.LineID, "toRoomId": in.ToRoomID, "reprice": in.Reprice, "effectiveDate": in.EffectiveDate}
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
			if (in.LineID != nil && allocs[i].LineID == *in.LineID) || (in.FromRoomID != nil && allocs[i].RoomID == *in.FromRoomID) {
				cur = &allocs[i]
			}
		}
		if cur == nil {
			return httpx.Invalid(httpx.Field("fromRoomId", "not_found", "the reservation has no current allocation in that room"))
		}
		start := cur.From
		if cur.Status == "in_house" && x.today.After(cur.From) {
			start = x.today
		}
		if in.EffectiveDate != nil {
			eff, _ := dates.Parse(*in.EffectiveDate)
			if eff.Before(cur.From) || !eff.Before(cur.To) {
				return httpx.Invalid(httpx.Field("effectiveDate", "range", "must fall within the current room segment"))
			}
			if cur.Status == "in_house" && eff.Before(x.today) {
				return httpx.Invalid(httpx.Field("effectiveDate", "past", "cannot be before today for an in-house stay"))
			}
			start = eff
		}
		toType, err := m.moveSegment(ctx, x, cur, in.ToRoomID, start, cur.Status == "in_house", in.Reason)
		if err != nil {
			return err
		}
		if in.Reprice {
			return m.rewriteNights(ctx, x, cur.LineID, cur.LineNo, toType, dates.Nights(x.arrival, x.departure), dates.Nights(start, cur.To), "reprice")
		}
		return nil
	})
}

// moveSegment ends allocation segment cur at start (or releases it when start is its first night)
// and allocates [start, cur.To) in room toRoomID with the same status, in the caller's transaction.
// It returns the target room's type, which becomes the line's room type.
func (m *Module) moveSegment(ctx context.Context, x *cmdCtx, cur *liveAlloc, toRoomID uuid.UUID, start time.Time, occupied bool, reason string) (uuid.UUID, error) {
	if cur.RoomID == toRoomID {
		return uuid.Nil, httpx.Invalid(httpx.Field("toRoomId", "same_room", "the guest is already in that room"))
	}
	// Lock both rooms in id order, the same order every allocation writer uses.
	if _, err := x.tx.Exec(ctx, `SELECT id FROM rooms WHERE id = ANY($1) ORDER BY id FOR UPDATE`, []uuid.UUID{cur.RoomID, toRoomID}); err != nil {
		return uuid.Nil, err
	}
	var toType uuid.UUID
	var toNumber string
	var active bool
	if err := x.tx.QueryRow(ctx, `SELECT room_type_id, number, is_active FROM rooms WHERE id = $1 AND property_id = $2`,
		toRoomID, x.prop.ID).Scan(&toType, &toNumber, &active); err != nil {
		if db.IsNoRows(err) {
			return uuid.Nil, httpx.Invalid(httpx.Field("toRoomId", "not_found", "room not found"))
		}
		return uuid.Nil, err
	}
	if !active {
		return uuid.Nil, httpx.Conflict("ROOM_UNAVAILABLE", "room "+toNumber+" is not in service")
	}
	var blocked bool
	if err := x.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_blocks WHERE room_id = $1 AND status = 'active' AND during && daterange($2::date, $3::date))`,
		toRoomID, start, cur.To).Scan(&blocked); err != nil {
		return uuid.Nil, err
	}
	if blocked {
		return uuid.Nil, httpx.Conflict("ROOM_UNAVAILABLE", "room "+toNumber+" is blocked for part of the stay")
	}
	var taken bool
	if err := x.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_allocations WHERE room_id = $1 AND status IN ('held', 'confirmed', 'in_house')
		AND stay && daterange($2::date, $3::date))`, toRoomID, start, cur.To).Scan(&taken); err != nil {
		return uuid.Nil, err
	}
	if taken {
		return uuid.Nil, httpx.Conflict("ROOM_UNAVAILABLE", "room "+toNumber+" is not available for those dates")
	}
	if start.Equal(cur.From) {
		if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = 'transferred', updated_at = now() WHERE id = $1`, cur.ID); err != nil {
			return uuid.Nil, err
		}
	} else if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'completed', stay = daterange(lower(stay), $2::date), updated_at = now()
		WHERE id = $1`, cur.ID, start); err != nil {
		return uuid.Nil, err
	}
	// The exclusion constraint is the final guard if the target room was taken concurrently.
	if _, err := InsertAllocation(ctx, x.tx, Allocation{TenantID: x.p.TenantID, PropertyID: x.prop.ID, RoomID: toRoomID, ReservationID: &x.id,
		LineID: &cur.LineID, LineNo: cur.LineNo, From: start, To: cur.To, Status: cur.Status}); err != nil {
		return uuid.Nil, err
	}
	if occupied {
		if _, err := x.tx.Exec(ctx, `UPDATE rooms SET housekeeping_status = 'cleaning' WHERE id = $1`, cur.RoomID); err != nil {
			return uuid.Nil, err
		}
		if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, cur.RoomID, "occupancy", "occupied", "vacant", "transfer out: "+reason, &x.p.IdentityID); err != nil {
			return uuid.Nil, err
		}
		if err := property.RecordRoomState(ctx, x.tx, x.p.TenantID, x.prop.ID, toRoomID, "occupancy", "vacant", "occupied", "transfer in: "+reason, &x.p.IdentityID); err != nil {
			return uuid.Nil, err
		}
	}
	if _, err := x.tx.Exec(ctx, `UPDATE reservation_lines SET room_type_id = $2 WHERE id = $1`, cur.LineID, toType); err != nil {
		return uuid.Nil, err
	}
	x.affected = append(x.affected, AffectedRoom{RoomID: cur.RoomID, RoomNumber: cur.Number, Change: "transferred_out"},
		AffectedRoom{RoomID: toRoomID, RoomNumber: toNumber, Change: "transferred_in"})
	return toType, nil
}

type reservationPatch struct {
	Arrival         *string    `json:"arrival" binding:"omitempty,date"`
	Departure       *string    `json:"departure" binding:"omitempty,date"`
	SpecialRequests *string    `json:"specialRequests" binding:"omitempty,max=2000"`
	Reprice         bool       `json:"reprice"`
	Reason          string     `json:"reason" binding:"max=500"`
	PrimaryGuestID  *uuid.UUID `json:"primaryGuestId"`
	Version         *int       `json:"version"`
	// ApplyCurrentPolicy re-pins the reservation to the policy version that applies to new bookings
	// now. Existing nightly prices are kept unless reprice is also true.
	ApplyCurrentPolicy bool `json:"applyCurrentPolicy"`
}

// patchReservation edits special requests and the primary guest, and changes stay dates. A date
// change moves or resizes the stay atomically: allocations are released and re-acquired in the
// same transaction (keeping the same rooms when possible; in-house guests keep their room), so if
// replacement inventory is unavailable the whole change rolls back. Nights present in both the old
// and new stay keep their confirmed price unless reprice is true.
func (m *Module) patchReservation(c *gin.Context) error {
	var in reservationPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	meta := map[string]any{"arrival": in.Arrival, "departure": in.Departure, "reprice": in.Reprice, "specialRequests": in.SpecialRequests != nil}
	action := "reservation.updated"
	switch {
	case in.Arrival != nil || in.Departure != nil:
		action = "reservation.dates_changed"
	case in.ApplyCurrentPolicy:
		action = "reservation.terms_changed"
	}
	return m.runCommand(c, action, in.Reason, meta, func(ctx context.Context, x *cmdCtx) error {
		if in.Version != nil {
			var version int
			if err := x.tx.QueryRow(ctx, `SELECT version FROM reservations WHERE id = $1`, x.id).Scan(&version); err != nil {
				return err
			}
			if version != *in.Version {
				return httpx.Conflict("VERSION_CONFLICT", "the reservation was changed by someone else; reload and retry").With("currentVersion", version)
			}
		}
		if in.SpecialRequests != nil {
			if _, err := x.tx.Exec(ctx, `UPDATE reservations SET notes = $2 WHERE id = $1`, x.id, *in.SpecialRequests); err != nil {
				return err
			}
		}
		if in.PrimaryGuestID != nil {
			var linked bool
			if err := x.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reservation_guests WHERE reservation_id = $1 AND guest_id = $2)`, x.id, *in.PrimaryGuestID).Scan(&linked); err != nil {
				return err
			}
			if !linked {
				return httpx.Invalid(httpx.Field("primaryGuestId", "not_linked", "guest is not on this reservation"))
			}
			if _, err := x.tx.Exec(ctx, `UPDATE reservation_guests SET is_primary = (guest_id = $2) WHERE reservation_id = $1`, x.id, *in.PrimaryGuestID); err != nil {
				return err
			}
			if _, err := x.tx.Exec(ctx, `UPDATE reservations SET primary_guest_id = $2 WHERE id = $1`, x.id, *in.PrimaryGuestID); err != nil {
				return err
			}
		}
		if in.ApplyCurrentPolicy {
			if err := m.repinPolicy(ctx, x, meta); err != nil {
				return err
			}
		}
		newArr, newDep := x.arrival, x.departure
		if in.Arrival != nil {
			newArr, _ = dates.Parse(*in.Arrival)
		}
		if in.Departure != nil {
			newDep, _ = dates.Parse(*in.Departure)
		}
		if newArr.Equal(x.arrival) && newDep.Equal(x.departure) && !in.Reprice {
			return nil
		}
		if err := dates.ValidateStay(newArr, newDep, MaxNights); err != nil {
			return httpx.Invalid(httpx.Field("departure", "range", err.Error()))
		}
		meta["previousArrival"], meta["previousDeparture"] = dates.Format(x.arrival), dates.Format(x.departure)
		return m.changeDates(ctx, x, newArr, newDep, in.Reprice)
	})
}

func (m *Module) changeDates(ctx context.Context, x *cmdCtx, newArr, newDep time.Time, reprice bool) error {
	if err := CheckDateChange(x.status, x.arrival, newArr, newDep, x.today); err != nil {
		return err
	}
	allocs, err := liveAllocations(ctx, x.tx, x.id)
	if err != nil {
		return err
	}
	var reqs []LineRequest
	segStart := map[int]time.Time{}
	lineType := map[int]uuid.UUID{}
	for _, a := range allocs {
		if _, err := x.tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = 'date_change', updated_at = now() WHERE id = $1`, a.ID); err != nil {
			return err
		}
		var typeID uuid.UUID
		if err := x.tx.QueryRow(ctx, `SELECT room_type_id FROM reservation_lines WHERE id = $1`, a.LineID).Scan(&typeID); err != nil {
			return err
		}
		lineType[a.LineNo] = typeID
		roomID := a.RoomID
		req := LineRequest{LineNo: a.LineNo, RoomTypeID: typeID, Field: "departure"}
		if a.Status == "in_house" {
			req.RoomID = &roomID // in-house guests stay in their room
			segStart[a.LineNo] = a.From
		} else {
			req.Preferred = &roomID
			segStart[a.LineNo] = newArr
		}
		reqs = append(reqs, req)
	}
	// In-house stays re-acquire only the current segment, from its start.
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
		newNights := dates.Nights(newArr, newDep)
		var redo []time.Time
		if reprice {
			redo = newNights
		}
		if err := m.rewriteNights(ctx, x, a.LineID, a.LineNo, lineType[a.LineNo], newNights, redo, "reprice"); err != nil {
			return err
		}
	}
	_, err = x.tx.Exec(ctx, `UPDATE reservations SET arrival = $2, departure = $3 WHERE id = $1`, x.id, newArr, newDep)
	return err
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
			rate, src := NightlyRate(base, d, roomTypeID, plan, rules)
			nights = append(nights, Night{Date: d, RateMinor: rate, Source: src})
		}
		line := []QuoteLine{{LineNo: lineNo, RoomTypeID: roomTypeID, RatePlanID: plan, Nights: nights}}
		// Percent discounts carry over to new nights; fixed-amount discounts applied at booking do not.
		if x.discount != nil && x.discount.Kind == "percent" {
			applyDiscount(line, x.discount)
		}
		// New and repriced nights are taxed with the reservation's pinned policy.
		pol, err := x.policy(ctx)
		if err != nil {
			return err
		}
		for j := range line[0].Nights {
			line[0].Nights[j].applyTax(pol.Rules.Tax)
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

// repinPolicy explicitly changes a reservation's agreed terms to the version that applies to new
// bookings now. It is the only path that changes an existing booking's terms, and it is audited with
// the previous and new versions.
func (m *Module) repinPolicy(ctx context.Context, x *cmdCtx, meta map[string]any) error {
	if x.status != StatusConfirmed && x.status != StatusCheckedIn {
		return transitionErr(x.status, "change the terms of")
	}
	v, err := policy.Resolve(ctx, x.tx, x.prop, x.now)
	if err != nil {
		return err
	}
	meta["previousPolicyVersionId"], meta["policyVersionId"] = x.policyVersionID, v.ID
	if v.ID == x.policyVersionID {
		return nil
	}
	if _, err := x.tx.Exec(ctx, `UPDATE reservations SET policy_version_id = $2, agreed_terms = $3 WHERE id = $1`,
		x.id, v.ID, policy.TermsFor(v, x.prop.Timezone)); err != nil {
		return err
	}
	x.policyVersionID, x.pol = v.ID, v
	return nil
}
