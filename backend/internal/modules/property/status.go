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

// CalendarAllocation is an occupancy interval on the calendar.
type CalendarAllocation struct {
	ID               uuid.UUID  `json:"id"`
	ReservationID    *uuid.UUID `json:"reservationId"`
	BookingReference *string    `json:"bookingReference"`
	GuestName        *string    `json:"guestName"`
	Status           string     `json:"status"`
	From             string     `json:"from"`
	To               string     `json:"to"`
}

// CalendarBlock is a maintenance or out-of-service interval.
type CalendarBlock struct {
	ID     uuid.UUID `json:"id"`
	Kind   string    `json:"kind"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
}

// CalendarRoom is one row of the room calendar.
type CalendarRoom struct {
	RoomID             uuid.UUID            `json:"roomId"`
	Number             string               `json:"number"`
	RoomTypeID         uuid.UUID            `json:"roomTypeId"`
	RoomTypeCode       string               `json:"roomTypeCode"`
	RoomTypeName       string               `json:"roomTypeName"`
	FloorName          *string              `json:"floorName"`
	HousekeepingStatus string               `json:"housekeepingStatus"`
	IsActive           bool                 `json:"isActive"`
	Allocations        []CalendarAllocation `json:"allocations"`
	Blocks             []CalendarBlock      `json:"blocks"`
}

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
	var rooms []CalendarRoom
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.number, rt.id, rt.code, rt.name, f.name, r.housekeeping_status, r.is_active
			FROM rooms r JOIN room_types rt ON rt.id = r.room_type_id LEFT JOIN floors f ON f.id = r.floor_id
			WHERE r.property_id = $1 AND ($2::uuid IS NULL OR r.room_type_id = $2)
			ORDER BY r.number`, prop.ID, roomType)
		if err != nil {
			return err
		}
		rooms, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CalendarRoom, error) {
			var x CalendarRoom
			err := r.Scan(&x.RoomID, &x.Number, &x.RoomTypeID, &x.RoomTypeCode, &x.RoomTypeName, &x.FloorName, &x.HousekeepingStatus, &x.IsActive)
			x.Allocations, x.Blocks = []CalendarAllocation{}, []CalendarBlock{}
			return x, err
		})
		if err != nil {
			return err
		}
		idx := map[uuid.UUID]int{}
		for i, r := range rooms {
			idx[r.RoomID] = i
		}
		window := `daterange($2::date, $3::date)`
		arows, err := tx.Query(ctx, `
			SELECT a.room_id, a.id, a.reservation_id, r.booking_reference, g.first_name || ' ' || g.last_name, a.status,
			       to_char(lower(a.stay), 'YYYY-MM-DD'), to_char(upper(a.stay), 'YYYY-MM-DD')
			FROM room_allocations a
			LEFT JOIN reservations r ON r.id = a.reservation_id
			LEFT JOIN guests g ON g.id = r.primary_guest_id
			WHERE a.property_id = $1 AND a.status IN ('held', 'confirmed', 'in_house', 'completed') AND a.stay && `+window+`
			ORDER BY lower(a.stay)`, prop.ID, from, to)
		if err != nil {
			return err
		}
		defer arows.Close()
		for arows.Next() {
			var roomID uuid.UUID
			var a CalendarAllocation
			if err := arows.Scan(&roomID, &a.ID, &a.ReservationID, &a.BookingReference, &a.GuestName, &a.Status, &a.From, &a.To); err != nil {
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
			SELECT room_id, id, kind, to_char(lower(during), 'YYYY-MM-DD'), to_char(upper(during), 'YYYY-MM-DD'), reason
			FROM room_blocks WHERE property_id = $1 AND status = 'active' AND during && `+window+` ORDER BY lower(during)`, prop.ID, from, to)
		if err != nil {
			return err
		}
		defer brows.Close()
		for brows.Next() {
			var roomID uuid.UUID
			var b CalendarBlock
			if err := brows.Scan(&roomID, &b.ID, &b.Kind, &b.From, &b.To, &b.Reason); err != nil {
				return err
			}
			if i, ok := idx[roomID]; ok {
				rooms[i].Blocks = append(rooms[i].Blocks, b)
			}
		}
		return brows.Err()
	})
	if err != nil {
		return err
	}
	if rooms == nil {
		rooms = []CalendarRoom{}
	}
	c.JSON(http.StatusOK, gin.H{"from": dates.Format(from), "to": dates.Format(to), "rooms": rooms})
	return nil
}

type housekeepingInput struct {
	Status string `json:"status" binding:"required,oneof=clean dirty cleaning inspected"`
	Reason string `json:"reason" binding:"max=500"`
}

func (m *Module) setHousekeeping(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roomId", "room")
	if err != nil {
		return err
	}
	var in housekeepingInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out Room
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var prev string
		if err := tx.QueryRow(ctx, `SELECT housekeeping_status FROM rooms WHERE id = $1 AND property_id = $2 FOR UPDATE`, id, prop.ID).Scan(&prev); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("room")
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE rooms SET housekeeping_status = $2 WHERE id = $1`, id, in.Status); err != nil {
			return err
		}
		if err := RecordRoomState(ctx, tx, p.TenantID, prop.ID, id, "housekeeping", prev, in.Status, in.Reason, &p.IdentityID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, roomRead, id)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Room])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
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
const blockRead = `SELECT ` + blockCols + ` FROM room_blocks b JOIN rooms r ON r.id = b.room_id WHERE b.id = $1`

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

// createBlock takes a room out of sale for a date range. It locks the room row (the same lock
// taken by allocation writers) and refuses ranges that overlap live allocations.
func (m *Module) createBlock(c *gin.Context) error {
	var in blockInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.To <= in.From {
		return httpx.Invalid(httpx.Field("to", "range", "must be after from"))
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	var out RoomBlock
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT true FROM rooms WHERE id = $1 AND property_id = $2 FOR UPDATE`, in.RoomID, prop.ID).Scan(&exists); err != nil {
			if db.IsNoRows(err) {
				return httpx.Invalid(httpx.Field("roomId", "not_found", "room not found"))
			}
			return err
		}
		var conflicts []string
		rows, err := tx.Query(ctx, `
			SELECT coalesce(r.booking_reference, 'hold') FROM room_allocations a LEFT JOIN reservations r ON r.id = a.reservation_id
			WHERE a.room_id = $1 AND a.status IN ('held', 'confirmed', 'in_house') AND a.stay && daterange($2::date, $3::date)`,
			in.RoomID, in.From, in.To)
		if err != nil {
			return err
		}
		if conflicts, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return httpx.Conflict(httpx.CodeRoomBlocked, "the room has reservations or holds in that range; transfer them first").
				With("conflictingReservations", conflicts)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO room_blocks (tenant_id, property_id, id, room_id, kind, during, reason, created_by)
			VALUES ($1, $2, $3, $4, $5, daterange($6::date, $7::date), $8, $9)`,
			p.TenantID, prop.ID, id, in.RoomID, in.Kind, in.From, in.To, in.Reason, p.IdentityID); err != nil {
			return err
		}
		if err := RecordRoomState(ctx, tx, p.TenantID, prop.ID, in.RoomID, "block", "", in.Kind+" "+in.From+".."+in.To, in.Reason, &p.IdentityID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "room.block_created", TargetType: "room", TargetID: in.RoomID.String(), Reason: in.Reason,
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"kind": in.Kind, "from": in.From, "to": in.To}}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, blockRead, id)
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
