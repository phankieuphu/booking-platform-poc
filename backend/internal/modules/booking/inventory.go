package booking

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Inventory rules:
//   - Writers lock every candidate room row (SELECT ... FOR UPDATE ordered by id) before reading
//     availability, so concurrent writers for the same rooms serialise without deadlocking.
//   - Expired holds in the property are released first in the same transaction.
//   - The room_allocations exclusion constraint is the final guard against double booking.

const blockingStatuses = `('held', 'confirmed', 'in_house')`

// ExpireHolds releases the allocations of every expired, still-active hold in the property.
func ExpireHolds(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, now time.Time) (int64, error) {
	tag, err := tx.Exec(ctx, `
		WITH expired AS (
		  UPDATE holds SET status = 'expired' WHERE property_id = $1 AND status = 'active' AND expires_at <= $2 RETURNING id)
		UPDATE room_allocations SET status = 'released', release_reason = 'hold_expired', updated_at = now()
		WHERE hold_id IN (SELECT id FROM expired) AND status = 'held'`, propertyID, now)
	return tag.RowsAffected(), err
}

// RoomType is the pricing and capacity view of a room type.
type RoomType struct {
	ID           uuid.UUID
	Code         string
	Name         string
	Description  string
	MaxAdults    int
	MaxChildren  int
	MaxOccupancy int
	BaseRate     int64
	Amenities    []string
	Published    bool
}

func loadRoomTypes(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID) (map[uuid.UUID]RoomType, []uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT id, code, name, description, max_adults, max_children, max_occupancy, base_rate_minor, amenities, is_published
		FROM room_types WHERE property_id = $1 ORDER BY code`, propertyID)
	if err != nil {
		return nil, nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RoomType])
	if err != nil {
		return nil, nil, err
	}
	out := map[uuid.UUID]RoomType{}
	order := make([]uuid.UUID, 0, len(list))
	for _, rt := range list {
		out[rt.ID] = rt
		order = append(order, rt.ID)
	}
	return out, order, nil
}

func loadRules(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, arrival, departure time.Time) ([]SeasonalRule, error) {
	rows, err := tx.Query(ctx, `SELECT id, room_type_id, rate_plan_id, lower(during), upper(during), days_of_week, adjustment_kind, adjustment_value, priority
		FROM seasonal_rules WHERE property_id = $1 AND is_active AND during && daterange($2::date, $3::date)`, propertyID, arrival, departure)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SeasonalRule])
}

// resolveRate picks the base nightly rate for a line: an explicit rate plan (which must be active,
// match the room type, and be public for public callers), otherwise the cheapest active public
// plan, otherwise the room type's base rate.
func resolveRate(ctx context.Context, tx pgx.Tx, rt RoomType, ratePlanID *uuid.UUID, publicOnly bool, field string) (int64, *uuid.UUID, error) {
	if ratePlanID != nil {
		var rate int64
		err := tx.QueryRow(ctx, `SELECT nightly_rate_minor FROM rate_plans WHERE id = $1 AND room_type_id = $2 AND is_active
			AND (is_public OR NOT $3)`, *ratePlanID, rt.ID, publicOnly).Scan(&rate)
		if db.IsNoRows(err) {
			return 0, nil, httpx.Invalid(httpx.Field(field, "not_found", "rate plan not available for this room type"))
		}
		return rate, ratePlanID, err
	}
	var id uuid.UUID
	var rate int64
	err := tx.QueryRow(ctx, `SELECT id, nightly_rate_minor FROM rate_plans WHERE room_type_id = $1 AND is_active AND is_public
		ORDER BY nightly_rate_minor, id LIMIT 1`, rt.ID).Scan(&id, &rate)
	if db.IsNoRows(err) {
		return rt.BaseRate, nil, nil
	}
	return rate, &id, err
}

// AvailableCounts returns the number of active rooms per room type free for the whole stay.
// Expired holds do not count as blocking even before they are released.
func AvailableCounts(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, arrival, departure, now time.Time) (map[uuid.UUID]int, error) {
	rows, err := tx.Query(ctx, `
		SELECT r.room_type_id, count(*)::int FROM rooms r
		WHERE r.property_id = $1 AND r.is_active
		  AND NOT EXISTS (
		    SELECT 1 FROM room_allocations a LEFT JOIN holds h ON h.id = a.hold_id
		    WHERE a.room_id = r.id AND a.status IN `+blockingStatuses+` AND a.stay && daterange($2::date, $3::date)
		      AND (a.status <> 'held' OR h.expires_at > $4))
		  AND NOT EXISTS (
		    SELECT 1 FROM room_blocks b WHERE b.room_id = r.id AND b.status = 'active' AND b.during && daterange($2::date, $3::date))
		GROUP BY r.room_type_id`, propertyID, arrival, departure, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// RoomRef identifies a physical room.
type RoomRef struct {
	ID     uuid.UUID
	Number string
	TypeID uuid.UUID
}

// LineRequest asks for one room of a type, optionally a specific room or a preferred room.
type LineRequest struct {
	LineNo     int
	RoomTypeID uuid.UUID
	RoomID     *uuid.UUID // required room (staff assignment); must be free
	Preferred  *uuid.UUID // keep this room if it is still free (date changes)
	Field      string     // input path for field errors
}

// AllocateRooms locks the candidate rooms and picks a free physical room for every line. It does
// not insert anything; callers insert allocations in the same transaction.
func AllocateRooms(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, reqs []LineRequest, arrival, departure time.Time) (map[int]RoomRef, error) {
	typeSet := map[uuid.UUID]bool{}
	for _, r := range reqs {
		typeSet[r.RoomTypeID] = true
	}
	types := make([]uuid.UUID, 0, len(typeSet))
	for t := range typeSet {
		types = append(types, t)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM rooms WHERE property_id = $1 AND room_type_id = ANY($2) ORDER BY id FOR UPDATE`,
		propertyID, types); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT r.id, r.number, r.room_type_id FROM rooms r
		WHERE r.property_id = $1 AND r.room_type_id = ANY($2) AND r.is_active
		  AND NOT EXISTS (SELECT 1 FROM room_allocations a WHERE a.room_id = r.id AND a.status IN `+blockingStatuses+`
		                  AND a.stay && daterange($3::date, $4::date))
		  AND NOT EXISTS (SELECT 1 FROM room_blocks b WHERE b.room_id = r.id AND b.status = 'active'
		                  AND b.during && daterange($3::date, $4::date))
		ORDER BY r.number, r.id`, propertyID, types, arrival, departure)
	if err != nil {
		return nil, err
	}
	free, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RoomRef])
	if err != nil {
		return nil, err
	}
	used := map[uuid.UUID]bool{}
	out := map[int]RoomRef{}
	take := func(pred func(RoomRef) bool) (RoomRef, bool) {
		for _, f := range free {
			if !used[f.ID] && pred(f) {
				used[f.ID] = true
				return f, true
			}
		}
		return RoomRef{}, false
	}
	// Explicit and preferred rooms first, so automatic picks do not steal them.
	sorted := append([]LineRequest(nil), reqs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return (sorted[i].RoomID != nil || sorted[i].Preferred != nil) && sorted[j].RoomID == nil && sorted[j].Preferred == nil
	})
	shortBy := map[uuid.UUID]int{}
	for _, r := range sorted {
		if r.RoomID != nil {
			ref, ok := take(func(f RoomRef) bool { return f.ID == *r.RoomID && f.TypeID == r.RoomTypeID })
			if !ok {
				return nil, httpx.Conflict(httpx.CodeInventory, "the selected room is not available for those dates").
					With("fieldErrors", []httpx.FieldError{httpx.Field(r.Field+".roomId", "unavailable", "room is not available")})
			}
			out[r.LineNo] = ref
			continue
		}
		if r.Preferred != nil {
			if ref, ok := take(func(f RoomRef) bool { return f.ID == *r.Preferred && f.TypeID == r.RoomTypeID }); ok {
				out[r.LineNo] = ref
				continue
			}
		}
		ref, ok := take(func(f RoomRef) bool { return f.TypeID == r.RoomTypeID })
		if !ok {
			shortBy[r.RoomTypeID]++
			continue
		}
		out[r.LineNo] = ref
	}
	if len(shortBy) > 0 {
		var details []map[string]any
		for t, n := range shortBy {
			avail := 0
			for _, f := range free {
				if f.TypeID == t {
					avail++
				}
			}
			details = append(details, map[string]any{"roomTypeId": t, "requested": avail + n, "available": avail})
		}
		return nil, httpx.Conflict(httpx.CodeInventory, "not enough rooms are available for those dates").With("unavailable", details)
	}
	return out, nil
}

// Allocation is a row to insert into room_allocations.
type Allocation struct {
	TenantID, PropertyID, RoomID uuid.UUID
	HoldID, ReservationID        *uuid.UUID
	LineID                       *uuid.UUID
	LineNo                       int
	From, To                     time.Time
	Status                       string
}

// InsertAllocation writes an allocation segment. An overlap raises the exclusion constraint.
func InsertAllocation(ctx context.Context, tx pgx.Tx, a Allocation) (uuid.UUID, error) {
	id := ids.New()
	_, err := tx.Exec(ctx, `
		INSERT INTO room_allocations (tenant_id, property_id, id, room_id, hold_id, reservation_id, reservation_line_id, line_no, stay, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, daterange($9::date, $10::date), $11)`,
		a.TenantID, a.PropertyID, id, a.RoomID, a.HoldID, a.ReservationID, a.LineID, a.LineNo, a.From, a.To, a.Status)
	return id, err
}

// ExpireAllHolds releases every expired, still-active hold visible in the current tenant scope
// (used by the worker's sweep; checkout and hold creation also expire holds inline).
func ExpireAllHolds(ctx context.Context, tx pgx.Tx, now time.Time) (int64, error) {
	tag, err := tx.Exec(ctx, `
		WITH expired AS (
		  UPDATE holds SET status = 'expired' WHERE status = 'active' AND expires_at <= $1 RETURNING id)
		UPDATE room_allocations SET status = 'released', release_reason = 'hold_expired', updated_at = now()
		WHERE hold_id IN (SELECT id FROM expired) AND status = 'held'`, now)
	return tag.RowsAffected(), err
}
