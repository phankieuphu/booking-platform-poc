package property

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// MaxCalendarDays bounds calendar queries.
const MaxCalendarDays = 93

// CalendarAllocation is an occupancy interval [startDate, endDate) on the calendar.
type CalendarAllocation struct {
	AllocationID     uuid.UUID  `json:"allocationId"`
	ReservationID    *uuid.UUID `json:"reservationId"`
	BookingReference *string    `json:"bookingReference"`
	GuestName        *string    `json:"guestName"`
	Status           string     `json:"status"`
	StartDate        string     `json:"startDate"`
	EndDate          string     `json:"endDate"`
}

// CalendarInterval is a maintenance or out-of-service interval [startDate, endDate).
type CalendarInterval struct {
	IntervalID uuid.UUID `json:"intervalId"`
	Status     string    `json:"status"`
	StartDate  string    `json:"startDate"`
	EndDate    string    `json:"endDate"`
	Reason     *string   `json:"reason"`
}

// CalendarRoom is one row of the room calendar.
type CalendarRoom struct {
	RoomID               uuid.UUID            `json:"roomId"`
	RoomNumber           string               `json:"roomNumber"`
	RoomTypeID           uuid.UUID            `json:"roomTypeId"`
	RoomTypeName         string               `json:"roomTypeName"`
	FloorName            *string              `json:"floorName"`
	OperationalStatus    string               `json:"operationalStatus"`
	Allocations          []CalendarAllocation `json:"allocations"`
	OperationalIntervals []CalendarInterval   `json:"operationalIntervals"`
	HousekeepingStatus   string               `json:"housekeepingStatus"`
	IsActive             bool                 `json:"isActive"`
}

// calendar returns every room with allocation segments and blocks overlapping [from, to).
// Allocation status is the reservation status ("hold" for unexpired holds).
func (m *Module) calendar(c *gin.Context) error {
	from, _, err := httpx.QueryDate(c, "from", true)
	if err != nil {
		return err
	}
	to, _, err := httpx.QueryDate(c, "to", true)
	if err != nil {
		return err
	}
	if !to.After(from) || dates.NightCount(from, to) > MaxCalendarDays {
		return httpx.Invalid(httpx.Field("to", "range", "must be after from and at most 93 days later"))
	}
	roomType, err := httpx.QueryUUID(c, "roomTypeId")
	if err != nil {
		return err
	}
	prop := auth.PropertyFrom(c)
	rooms := []CalendarRoom{}
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.number, rt.id, rt.name, f.name, `+OperationalStatusSQL("$3")+`, r.housekeeping_status, r.is_active
			FROM rooms r JOIN room_types rt ON rt.id = r.room_type_id LEFT JOIN floors f ON f.id = r.floor_id
			WHERE r.property_id = $1 AND ($2::uuid IS NULL OR r.room_type_id = $2)
			ORDER BY r.number`, prop.ID, roomType, m.today(c))
		if err != nil {
			return err
		}
		rooms, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CalendarRoom, error) {
			var x CalendarRoom
			err := r.Scan(&x.RoomID, &x.RoomNumber, &x.RoomTypeID, &x.RoomTypeName, &x.FloorName, &x.OperationalStatus, &x.HousekeepingStatus, &x.IsActive)
			x.Allocations, x.OperationalIntervals = []CalendarAllocation{}, []CalendarInterval{}
			return x, err
		})
		if err != nil {
			return err
		}
		idx := map[uuid.UUID]int{}
		for i, r := range rooms {
			idx[r.RoomID] = i
		}
		arows, err := tx.Query(ctx, `
			SELECT a.room_id, a.id, a.reservation_id, r.booking_reference, g.first_name || ' ' || g.last_name,
			       CASE WHEN a.status = 'held' THEN 'hold' ELSE r.status END,
			       to_char(lower(a.stay), 'YYYY-MM-DD'), to_char(upper(a.stay), 'YYYY-MM-DD')
			FROM room_allocations a
			LEFT JOIN holds h ON h.id = a.hold_id
			LEFT JOIN reservations r ON r.id = a.reservation_id
			LEFT JOIN guests g ON g.id = r.primary_guest_id
			WHERE a.property_id = $1 AND a.status IN ('held', 'confirmed', 'in_house', 'completed')
			  AND a.stay && daterange($2::date, $3::date) AND (a.status <> 'held' OR h.expires_at > $4)
			ORDER BY lower(a.stay)`, prop.ID, from, to, m.Clock.Now())
		if err != nil {
			return err
		}
		defer arows.Close()
		for arows.Next() {
			var roomID uuid.UUID
			var a CalendarAllocation
			if err := arows.Scan(&roomID, &a.AllocationID, &a.ReservationID, &a.BookingReference, &a.GuestName, &a.Status, &a.StartDate, &a.EndDate); err != nil {
				return err
			}
			if i, ok := idx[roomID]; ok {
				rooms[i].Allocations = append(rooms[i].Allocations, a)
			}
		}
		if err := arows.Err(); err != nil {
			return err
		}
		brows, err := tx.Query(ctx, `
			SELECT room_id, id, kind, to_char(lower(during), 'YYYY-MM-DD'), to_char(upper(during), 'YYYY-MM-DD'), nullif(reason, '')
			FROM room_blocks WHERE property_id = $1 AND status = 'active' AND during && daterange($2::date, $3::date) ORDER BY lower(during)`,
			prop.ID, from, to)
		if err != nil {
			return err
		}
		defer brows.Close()
		for brows.Next() {
			var roomID uuid.UUID
			var b CalendarInterval
			if err := brows.Scan(&roomID, &b.IntervalID, &b.Status, &b.StartDate, &b.EndDate, &b.Reason); err != nil {
				return err
			}
			if i, ok := idx[roomID]; ok {
				rooms[i].OperationalIntervals = append(rooms[i].OperationalIntervals, b)
			}
		}
		return brows.Err()
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, gin.H{"propertyId": prop.ID, "from": dates.Format(from), "to": dates.Format(to),
		"currency": prop.Currency, "timeZone": prop.Timezone, "rooms": rooms})
	return nil
}

type roomStatusInput struct {
	Status    string  `json:"status" binding:"required,oneof=available cleaning maintenance out_of_service"`
	StartDate *string `json:"startDate" binding:"omitempty,date"`
	EndDate   *string `json:"endDate" binding:"omitempty,date"`
	Reason    string  `json:"reason" binding:"max=500"`
}

// setRoomStatus is the operational status command.
//   - maintenance | out_of_service: blocks the room for [startDate, endDate) (defaults: today, one
//     night). Refused with 409 when the range overlaps holds, reservations, or another block.
//   - cleaning: sets housekeeping to cleaning.
//   - available: sets housekeeping to clean and ends any block covering startDate (default today):
//     blocks starting earlier are shortened to end there; blocks starting then are cancelled.
func (m *Module) setRoomStatus(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roomId", "room")
	if err != nil {
		return err
	}
	var in roomStatusInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, today := auth.FromContext(c), auth.PropertyFrom(c), m.today(c)
	start := today
	if in.StartDate != nil {
		start, _ = dates.Parse(*in.StartDate)
	}
	end := start.AddDate(0, 0, 1)
	if in.EndDate != nil {
		end, _ = dates.Parse(*in.EndDate)
	}
	if !end.After(start) {
		return httpx.Invalid(httpx.Field("endDate", "range", "must be after startDate (endDate is exclusive)"))
	}
	var out Room
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var hk string
		if err := tx.QueryRow(ctx, `SELECT housekeeping_status FROM rooms WHERE id = $1 AND property_id = $2 FOR UPDATE`, id, prop.ID).Scan(&hk); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("room")
			}
			return err
		}
		switch in.Status {
		case "maintenance", "out_of_service":
			if in.Reason == "" {
				return httpx.Invalid(httpx.Field("reason", "required", "is required for maintenance and out-of-service"))
			}
			if err := m.insertBlock(ctx, tx, p, prop.ID, id, in.Status, start, end, in.Reason, httpx.RequestID(c)); err != nil {
				return err
			}
		case "cleaning", "available":
			target := "cleaning"
			if in.Status == "available" {
				target = "clean"
				rows, err := tx.Query(ctx, `SELECT id, lower(during) FROM room_blocks WHERE room_id = $1 AND status = 'active'
					AND during @> $2::date FOR UPDATE`, id, start)
				if err != nil {
					return err
				}
				type blk struct {
					ID    uuid.UUID
					Start time.Time
				}
				blocks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[blk])
				if err != nil {
					return err
				}
				for _, b := range blocks {
					if b.Start.Before(start) {
						_, err = tx.Exec(ctx, `UPDATE room_blocks SET during = daterange(lower(during), $2::date) WHERE id = $1`, b.ID, start)
					} else {
						_, err = tx.Exec(ctx, `UPDATE room_blocks SET status = 'cancelled' WHERE id = $1`, b.ID)
					}
					if err != nil {
						return err
					}
					if err := RecordRoomState(ctx, tx, p.TenantID, prop.ID, id, "block", "active", "ended "+dates.Format(start), in.Reason, &p.IdentityID); err != nil {
						return err
					}
				}
			}
			if hk != target {
				if _, err := tx.Exec(ctx, `UPDATE rooms SET housekeeping_status = $2 WHERE id = $1`, id, target); err != nil {
					return err
				}
				if err := RecordRoomState(ctx, tx, p.TenantID, prop.ID, id, "housekeeping", hk, target, in.Reason, &p.IdentityID); err != nil {
					return err
				}
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "room.status_changed", TargetType: "room", TargetID: id.String(), Reason: in.Reason, RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"status": in.Status, "startDate": dates.Format(start), "endDate": dates.Format(end)}}); err != nil {
			return err
		}
		out, err = readOne[Room](ctx, tx, "room", roomRead, id, today)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusOK, out)
	return nil
}

// insertBlock takes a room out of sale for [from, to). The caller holds the room row lock (the
// same lock allocation writers take) so the overlap check cannot race a booking.
func (m *Module) insertBlock(ctx context.Context, tx pgx.Tx, p *auth.Principal, propertyID, roomID uuid.UUID, kind string, from, to time.Time, reason, requestID string) error {
	rows, err := tx.Query(ctx, `
		SELECT coalesce(r.booking_reference, 'hold') FROM room_allocations a
		LEFT JOIN reservations r ON r.id = a.reservation_id LEFT JOIN holds h ON h.id = a.hold_id
		WHERE a.room_id = $1 AND a.status IN ('held', 'confirmed', 'in_house') AND a.stay && daterange($2::date, $3::date)
		  AND (a.status <> 'held' OR h.expires_at > $4)`, roomID, from, to, m.Clock.Now())
	if err != nil {
		return err
	}
	conflicts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return httpx.Conflict(httpx.CodeRoomBlocked, "the room has reservations or holds in that range; transfer them first").
			With("conflictingReservations", conflicts)
	}
	// Expired holds that still occupy the range are released so they do not linger.
	if _, err := tx.Exec(ctx, `UPDATE room_allocations SET status = 'released', release_reason = 'hold_expired'
		WHERE room_id = $1 AND status = 'held' AND stay && daterange($2::date, $3::date)`, roomID, from, to); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO room_blocks (tenant_id, property_id, id, room_id, kind, during, reason, created_by)
		VALUES ($1, $2, $3, $4, $5, daterange($6::date, $7::date), $8, $9)`,
		p.TenantID, propertyID, ids.New(), roomID, kind, from, to, reason, p.IdentityID); err != nil {
		return err
	}
	return RecordRoomState(ctx, tx, p.TenantID, propertyID, roomID, "block", "", kind+" "+dates.Format(from)+".."+dates.Format(to), reason, &p.IdentityID)
}

// RecordRoomState appends to the room's operational history.
func RecordRoomState(ctx context.Context, tx pgx.Tx, tenantID, propertyID, roomID uuid.UUID, changeType, from, to, reason string, actor *uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO room_state_history (tenant_id, property_id, id, room_id, change_type, from_value, to_value, reason, actor_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, tenantID, propertyID, ids.New(), roomID, changeType, from, to, reason, actor)
	return err
}

// RoomBlock is a maintenance or out-of-service interval.
type RoomBlock struct {
	ID         uuid.UUID `json:"id"`
	RoomID     uuid.UUID `json:"roomId"`
	RoomNumber string    `json:"roomNumber"`
	Kind       string    `json:"kind"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	Reason     string    `json:"reason"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
}

const blockCols = `b.id, b.room_id, r.number, b.kind, to_char(lower(b.during), 'YYYY-MM-DD'), to_char(upper(b.during), 'YYYY-MM-DD'),
	b.reason, b.status, b.created_at`
const blockCols2 = `SELECT ` + blockCols + ` FROM room_blocks b JOIN rooms r ON r.id = b.room_id`
const blockRead = blockCols2 + ` WHERE b.id = $1`

type blockInput struct {
	RoomID uuid.UUID `json:"roomId" binding:"required"`
	Kind   string    `json:"kind" binding:"required,oneof=maintenance out_of_service"`
	From   string    `json:"from" binding:"required,date"`
	To     string    `json:"to" binding:"required,date"`
	Reason string    `json:"reason" binding:"required,min=1,max=500"`
}

func (m *Module) listBlocks(c *gin.Context) error {
	from, hasFrom, err := httpx.QueryDate(c, "from", false)
	if err != nil {
		return err
	}
	to, hasTo, err := httpx.QueryDate(c, "to", false)
	if err != nil {
		return err
	}
	if !hasFrom {
		from = dates.MustParse("1900-01-01")
	}
	if !hasTo {
		to = dates.MustParse("9999-01-01")
	}
	return listRows[RoomBlock](m, c, `SELECT `+blockCols+` FROM room_blocks b JOIN rooms r ON r.id = b.room_id
		WHERE b.property_id = $1 AND b.status = 'active' AND b.during && daterange($2::date, $3::date) ORDER BY lower(b.during), r.number`, from, to)
}

// createBlock takes a room out of sale for [from, to) (extra endpoint; see setRoomStatus).
func (m *Module) createBlock(c *gin.Context) error {
	var in blockInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	from, _ := dates.Parse(in.From)
	to, _ := dates.Parse(in.To)
	if !to.After(from) {
		return httpx.Invalid(httpx.Field("to", "range", "must be after from"))
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out RoomBlock
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT true FROM rooms WHERE id = $1 AND property_id = $2 FOR UPDATE`, in.RoomID, prop.ID).Scan(&exists); err != nil {
			if db.IsNoRows(err) {
				return httpx.Invalid(httpx.Field("roomId", "not_found", "room not found"))
			}
			return err
		}
		if err := m.insertBlock(ctx, tx, p, prop.ID, in.RoomID, in.Kind, from, to, in.Reason, httpx.RequestID(c)); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "room.block_created", TargetType: "room", TargetID: in.RoomID.String(), Reason: in.Reason,
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"kind": in.Kind, "from": in.From, "to": in.To}}); err != nil {
			return err
		}
		var err error
		out, err = readOne[RoomBlock](ctx, tx, "room block", blockCols2+` WHERE b.room_id = $1 AND b.status = 'active' AND lower(b.during) = $2::date`, in.RoomID, from)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusCreated, out)
	return nil
}

type cancelBlockInput struct {
	Reason string `json:"reason" binding:"max=500"`
}

func (m *Module) cancelBlock(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "blockId", "room block")
	if err != nil {
		return err
	}
	var in cancelBlockInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out RoomBlock
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var roomID uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE room_blocks SET status = 'cancelled' WHERE id = $1 AND property_id = $2 AND status = 'active'
			RETURNING room_id`, id, prop.ID).Scan(&roomID); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("room block")
			}
			return err
		}
		if err := RecordRoomState(ctx, tx, p.TenantID, prop.ID, roomID, "block", "active", "cancelled", in.Reason, &p.IdentityID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "room.block_cancelled", TargetType: "room_block", TargetID: id.String(), Reason: in.Reason, RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, blockRead, id)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[RoomBlock])
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusOK, out)
	return nil
}

// RoomStateChange is a room history entry.
type RoomStateChange struct {
	ID         uuid.UUID  `json:"id"`
	ChangeType string     `json:"changeType"`
	From       *string    `json:"from"`
	To         *string    `json:"to"`
	Reason     string     `json:"reason"`
	ActorID    *uuid.UUID `json:"actorId"`
	OccurredAt time.Time  `json:"occurredAt"`
}

func (m *Module) roomHistory(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roomId", "room")
	if err != nil {
		return err
	}
	return listRows[RoomStateChange](m, c, `SELECT h.id, h.change_type, h.from_value, h.to_value, h.reason, h.actor_id, h.occurred_at
		FROM room_state_history h WHERE h.property_id = $1 AND h.room_id = $2 ORDER BY h.occurred_at DESC LIMIT 200`, id)
}
