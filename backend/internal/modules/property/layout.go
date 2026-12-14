package property

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// listRows runs a property-scoped query and returns {items, nextCursor: null}.
func listRows[T any](m *Module, c *gin.Context, sql string, args ...any) error {
	prop := auth.PropertyFrom(c)
	var items []T
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, append([]any{prop.ID}, args...)...)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[T])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, 10000, func(T) any { return nil }))
	return nil
}

// writeRow executes a mutation then reads back one row, mapping "no row" to 404 and unique
// violations to 409.
func writeRow[T any](m *Module, c *gin.Context, status int, what, mutation string, margs []any, read string, id uuid.UUID) error {
	var out T
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, mutation, margs...)
		if err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a "+what+" with the same name, code, or number already exists")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound(what)
		}
		rows, err := tx.Query(ctx, read, id)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+auth.PropertyFrom(c).ID.String())
	c.JSON(status, out)
	return nil
}

// ---- Buildings and floors ----

type Building struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type buildingInput struct {
	Name string `json:"name" binding:"required,min=1,max=120"`
}

const buildingRead = `SELECT id, name FROM buildings WHERE id = $1`

func (m *Module) listBuildings(c *gin.Context) error {
	return listRows[Building](m, c, `SELECT id, name FROM buildings WHERE property_id = $1 ORDER BY name, id`)
}

func (m *Module) createBuilding(c *gin.Context) error {
	var in buildingInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[Building](m, c, http.StatusCreated, "building",
		`INSERT INTO buildings (tenant_id, property_id, id, name) VALUES ($1, $2, $3, $4)`,
		[]any{p.TenantID, prop.ID, id, in.Name}, buildingRead, id)
}

func (m *Module) patchBuilding(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "buildingId", "building")
	if err != nil {
		return err
	}
	var in buildingInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return writeRow[Building](m, c, http.StatusOK, "building",
		`UPDATE buildings SET name = $3 WHERE id = $1 AND property_id = $2`, []any{id, auth.PropertyFrom(c).ID, in.Name}, buildingRead, id)
}

type Floor struct {
	ID         uuid.UUID `json:"id"`
	BuildingID uuid.UUID `json:"buildingId"`
	Level      int       `json:"level"`
	Name       string    `json:"name"`
}

type floorInput struct {
	BuildingID uuid.UUID `json:"buildingId" binding:"required"`
	Level      int       `json:"level" binding:"min=-10,max=300"`
	Name       string    `json:"name" binding:"required,min=1,max=120"`
}

type floorPatch struct {
	Level *int    `json:"level" binding:"omitempty,min=-10,max=300"`
	Name  *string `json:"name" binding:"omitempty,min=1,max=120"`
}

const floorRead = `SELECT id, building_id, level, name FROM floors WHERE id = $1`

func (m *Module) listFloors(c *gin.Context) error {
	b, err := httpx.QueryUUID(c, "buildingId")
	if err != nil {
		return err
	}
	return listRows[Floor](m, c, `SELECT id, building_id, level, name FROM floors WHERE property_id = $1
		AND ($2::uuid IS NULL OR building_id = $2) ORDER BY building_id, level`, b)
}

func (m *Module) createFloor(c *gin.Context) error {
	var in floorInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[Floor](m, c, http.StatusCreated, "floor",
		`INSERT INTO floors (tenant_id, property_id, building_id, id, level, name) VALUES ($1, $2, $3, $4, $5, $6)`,
		[]any{p.TenantID, prop.ID, in.BuildingID, id, in.Level, in.Name}, floorRead, id)
}

func (m *Module) patchFloor(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "floorId", "floor")
	if err != nil {
		return err
	}
	var in floorPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return writeRow[Floor](m, c, http.StatusOK, "floor",
		`UPDATE floors SET level = coalesce($3, level), name = coalesce($4, name) WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Level, in.Name}, floorRead, id)
}

// ---- Room types ----

type RoomType struct {
	ID           uuid.UUID   `json:"id"`
	Code         string      `json:"code"`
	Name         string      `json:"name"`
	Description  string      `json:"description"`
	MaxAdults    int         `json:"maxAdults"`
	MaxChildren  int         `json:"maxChildren"`
	MaxOccupancy int         `json:"maxOccupancy"`
	BaseRate     money.Money `json:"baseRate"`
	Amenities    []string    `json:"amenities"`
	IsPublished  bool        `json:"isPublished"`
	RoomCount    int         `json:"roomCount"`
}

const roomTypeCols = `rt.id, rt.code, rt.name, rt.description, rt.max_adults, rt.max_children, rt.max_occupancy,
	jsonb_build_object('amountMinor', rt.base_rate_minor, 'currency', p.currency), rt.amenities, rt.is_published,
	(SELECT count(*) FROM rooms r WHERE r.room_type_id = rt.id AND r.is_active)::int`
const roomTypeRead = `SELECT ` + roomTypeCols + ` FROM room_types rt JOIN properties p ON p.id = rt.property_id WHERE rt.id = $1`

type roomTypeInput struct {
	Code          string   `json:"code" binding:"required,min=1,max=16,uppercase"`
	Name          string   `json:"name" binding:"required,min=1,max=120"`
	Description   string   `json:"description" binding:"max=5000"`
	MaxAdults     int      `json:"maxAdults" binding:"required,min=1,max=20"`
	MaxChildren   int      `json:"maxChildren" binding:"min=0,max=20"`
	MaxOccupancy  int      `json:"maxOccupancy" binding:"required,min=1,max=40"`
	BaseRateMinor int64    `json:"baseRateMinor" binding:"min=0,max=100000000000"`
	Amenities     []string `json:"amenities" binding:"max=50,dive,min=1,max=60"`
	IsPublished   *bool    `json:"isPublished"`
}

type roomTypePatch struct {
	Name          *string   `json:"name" binding:"omitempty,min=1,max=120"`
	Description   *string   `json:"description" binding:"omitempty,max=5000"`
	MaxAdults     *int      `json:"maxAdults" binding:"omitempty,min=1,max=20"`
	MaxChildren   *int      `json:"maxChildren" binding:"omitempty,min=0,max=20"`
	MaxOccupancy  *int      `json:"maxOccupancy" binding:"omitempty,min=1,max=40"`
	BaseRateMinor *int64    `json:"baseRateMinor" binding:"omitempty,min=0,max=100000000000"`
	Amenities     *[]string `json:"amenities" binding:"omitempty,max=50,dive,min=1,max=60"`
	IsPublished   *bool     `json:"isPublished"`
}

func (m *Module) listRoomTypes(c *gin.Context) error {
	return listRows[RoomType](m, c, `SELECT `+roomTypeCols+` FROM room_types rt JOIN properties p ON p.id = rt.property_id
		WHERE rt.property_id = $1 ORDER BY rt.code`)
}

func (m *Module) createRoomType(c *gin.Context) error {
	var in roomTypeInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.Amenities == nil {
		in.Amenities = []string{}
	}
	if in.MaxOccupancy < in.MaxAdults {
		return httpx.Invalid(httpx.Field("maxOccupancy", "range", "must be at least maxAdults"))
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[RoomType](m, c, http.StatusCreated, "room type",
		`INSERT INTO room_types (tenant_id, property_id, id, code, name, description, max_adults, max_children, max_occupancy,
		   base_rate_minor, amenities, is_published) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, coalesce($12, true))`,
		[]any{p.TenantID, prop.ID, id, in.Code, in.Name, in.Description, in.MaxAdults, in.MaxChildren, in.MaxOccupancy,
			in.BaseRateMinor, in.Amenities, in.IsPublished}, roomTypeRead, id)
}

func (m *Module) patchRoomType(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roomTypeId", "room type")
	if err != nil {
		return err
	}
	var in roomTypePatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return writeRow[RoomType](m, c, http.StatusOK, "room type",
		`UPDATE room_types SET name = coalesce($3, name), description = coalesce($4, description),
		   max_adults = coalesce($5, max_adults), max_children = coalesce($6, max_children),
		   max_occupancy = coalesce($7, max_occupancy), base_rate_minor = coalesce($8, base_rate_minor),
		   amenities = coalesce($9, amenities), is_published = coalesce($10, is_published)
		 WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Name, in.Description, in.MaxAdults, in.MaxChildren, in.MaxOccupancy,
			in.BaseRateMinor, in.Amenities, in.IsPublished}, roomTypeRead, id)
}

// ---- Rooms ----

type Room struct {
	ID                 uuid.UUID  `json:"id"`
	Number             string     `json:"number"`
	RoomTypeID         uuid.UUID  `json:"roomTypeId"`
	RoomTypeCode       string     `json:"roomTypeCode"`
	FloorID            *uuid.UUID `json:"floorId"`
	HousekeepingStatus string     `json:"housekeepingStatus"`
	IsActive           bool       `json:"isActive"`
	Notes              string     `json:"notes"`
}

const roomCols = `r.id, r.number, r.room_type_id, rt.code, r.floor_id, r.housekeeping_status, r.is_active, r.notes`
const roomRead = `SELECT ` + roomCols + ` FROM rooms r JOIN room_types rt ON rt.id = r.room_type_id WHERE r.id = $1`

type roomInput struct {
	Number     string     `json:"number" binding:"required,min=1,max=20"`
	RoomTypeID uuid.UUID  `json:"roomTypeId" binding:"required"`
	FloorID    *uuid.UUID `json:"floorId"`
	Notes      string     `json:"notes" binding:"max=2000"`
}

type roomPatch struct {
	Number     *string    `json:"number" binding:"omitempty,min=1,max=20"`
	RoomTypeID *uuid.UUID `json:"roomTypeId"`
	FloorID    *uuid.UUID `json:"floorId"`
	IsActive   *bool      `json:"isActive"`
	Notes      *string    `json:"notes" binding:"omitempty,max=2000"`
}

func (m *Module) listRooms(c *gin.Context) error {
	rt, err := httpx.QueryUUID(c, "roomTypeId")
	if err != nil {
		return err
	}
	hk, err := httpx.QueryEnum(c, "housekeepingStatus", "clean", "dirty", "cleaning", "inspected")
	if err != nil {
		return err
	}
	return listRows[Room](m, c, `SELECT `+roomCols+` FROM rooms r JOIN room_types rt ON rt.id = r.room_type_id
		WHERE r.property_id = $1 AND ($2::uuid IS NULL OR r.room_type_id = $2) AND ($3 = '' OR r.housekeeping_status = $3)
		ORDER BY r.number`, rt, hk)
}

func (m *Module) createRoom(c *gin.Context) error {
	var in roomInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[Room](m, c, http.StatusCreated, "room",
		`INSERT INTO rooms (tenant_id, property_id, id, room_type_id, floor_id, number, notes) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		[]any{p.TenantID, prop.ID, id, in.RoomTypeID, in.FloorID, in.Number, in.Notes}, roomRead, id)
}

// patchRoom edits a room. Changing the room type or deactivating a room with future blocking
// allocations is refused, because those stays were sold against the current configuration.
func (m *Module) patchRoom(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roomId", "room")
	if err != nil {
		return err
	}
	var in roomPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	prop := auth.PropertyFrom(c)
	if in.RoomTypeID != nil || (in.IsActive != nil && !*in.IsActive) {
		today := prop.BusinessDate(m.Clock.Now())
		var busy bool
		err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_allocations WHERE room_id = $1
				AND status IN ('held', 'confirmed', 'in_house') AND upper(stay) > $2)`, id, today).Scan(&busy)
		})
		if err != nil {
			return err
		}
		if busy {
			return httpx.Conflict("room_has_allocations", "the room has current or future allocations; transfer them first")
		}
	}
	return writeRow[Room](m, c, http.StatusOK, "room",
		`UPDATE rooms SET number = coalesce($3, number), room_type_id = coalesce($4, room_type_id),
		   floor_id = coalesce($5, floor_id), is_active = coalesce($6, is_active), notes = coalesce($7, notes)
		 WHERE id = $1 AND property_id = $2`,
		[]any{id, prop.ID, in.Number, in.RoomTypeID, in.FloorID, in.IsActive, in.Notes}, roomRead, id)
}

// ---- Rate plans ----

type RatePlan struct {
	ID          uuid.UUID   `json:"id"`
	RoomTypeID  uuid.UUID   `json:"roomTypeId"`
	Code        string      `json:"code"`
	Name        string      `json:"name"`
	NightlyRate money.Money `json:"nightlyRate"`
	IsPublic    bool        `json:"isPublic"`
	IsActive    bool        `json:"isActive"`
}

const ratePlanCols = `rp.id, rp.room_type_id, rp.code, rp.name,
	jsonb_build_object('amountMinor', rp.nightly_rate_minor, 'currency', p.currency), rp.is_public, rp.is_active`
const ratePlanRead = `SELECT ` + ratePlanCols + ` FROM rate_plans rp JOIN properties p ON p.id = rp.property_id WHERE rp.id = $1`

type ratePlanInput struct {
	RoomTypeID       uuid.UUID `json:"roomTypeId" binding:"required"`
	Code             string    `json:"code" binding:"required,min=1,max=24,uppercase"`
	Name             string    `json:"name" binding:"required,min=1,max=120"`
	NightlyRateMinor int64     `json:"nightlyRateMinor" binding:"min=0,max=100000000000"`
	IsPublic         *bool     `json:"isPublic"`
}

type ratePlanPatch struct {
	Name             *string `json:"name" binding:"omitempty,min=1,max=120"`
	NightlyRateMinor *int64  `json:"nightlyRateMinor" binding:"omitempty,min=0,max=100000000000"`
	IsPublic         *bool   `json:"isPublic"`
	IsActive         *bool   `json:"isActive"`
}

func (m *Module) listRatePlans(c *gin.Context) error {
	return listRows[RatePlan](m, c, `SELECT `+ratePlanCols+` FROM rate_plans rp JOIN properties p ON p.id = rp.property_id
		WHERE rp.property_id = $1 ORDER BY rp.code`)
}

func (m *Module) createRatePlan(c *gin.Context) error {
	var in ratePlanInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[RatePlan](m, c, http.StatusCreated, "rate plan",
		`INSERT INTO rate_plans (tenant_id, property_id, id, room_type_id, code, name, nightly_rate_minor, is_public)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, coalesce($8, true))`,
		[]any{p.TenantID, prop.ID, id, in.RoomTypeID, in.Code, in.Name, in.NightlyRateMinor, in.IsPublic}, ratePlanRead, id)
}

// patchRatePlan changes future quotes only; confirmed reservations keep their nightly snapshots.
func (m *Module) patchRatePlan(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "ratePlanId", "rate plan")
	if err != nil {
		return err
	}
	var in ratePlanPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return writeRow[RatePlan](m, c, http.StatusOK, "rate plan",
		`UPDATE rate_plans SET name = coalesce($3, name), nightly_rate_minor = coalesce($4, nightly_rate_minor),
		   is_public = coalesce($5, is_public), is_active = coalesce($6, is_active) WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Name, in.NightlyRateMinor, in.IsPublic, in.IsActive}, ratePlanRead, id)
}

// ---- Seasonal rules ----

type SeasonalRule struct {
	ID              uuid.UUID  `json:"id"`
	Name            string     `json:"name"`
	RoomTypeID      *uuid.UUID `json:"roomTypeId"`
	From            string     `json:"from"`
	To              string     `json:"to"`
	DaysOfWeek      int        `json:"daysOfWeek"`
	AdjustmentKind  string     `json:"adjustmentKind"`
	AdjustmentValue int64      `json:"adjustmentValue"`
	Priority        int        `json:"priority"`
	IsActive        bool       `json:"isActive"`
}

const seasonalCols = `id, name, room_type_id, to_char(lower(during), 'YYYY-MM-DD'), to_char(upper(during), 'YYYY-MM-DD'),
	days_of_week, adjustment_kind, adjustment_value, priority, is_active`
const seasonalRead = `SELECT ` + seasonalCols + ` FROM seasonal_rules WHERE id = $1`

type seasonalInput struct {
	Name            string     `json:"name" binding:"required,min=1,max=120"`
	RoomTypeID      *uuid.UUID `json:"roomTypeId"`
	From            string     `json:"from" binding:"required,date"`
	To              string     `json:"to" binding:"required,date"`
	DaysOfWeek      *int       `json:"daysOfWeek" binding:"omitempty,min=1,max=127"`
	AdjustmentKind  string     `json:"adjustmentKind" binding:"required,oneof=percent amount override"`
	AdjustmentValue int64      `json:"adjustmentValue" binding:"min=-100000000000,max=100000000000"`
	Priority        int        `json:"priority" binding:"min=-1000,max=1000"`
}

type seasonalPatch struct {
	Name     *string `json:"name" binding:"omitempty,min=1,max=120"`
	Priority *int    `json:"priority" binding:"omitempty,min=-1000,max=1000"`
	IsActive *bool   `json:"isActive"`
}

func (m *Module) listSeasonalRules(c *gin.Context) error {
	return listRows[SeasonalRule](m, c, `SELECT `+seasonalCols+` FROM seasonal_rules WHERE property_id = $1 ORDER BY lower(during), priority DESC`)
}

func (m *Module) createSeasonalRule(c *gin.Context) error {
	var in seasonalInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.To <= in.From {
		return httpx.Invalid(httpx.Field("to", "range", "must be after from"))
	}
	switch in.AdjustmentKind {
	case "percent":
		if in.AdjustmentValue < -10000 || in.AdjustmentValue > 100000 {
			return httpx.Invalid(httpx.Field("adjustmentValue", "range", "percent adjustments are basis points between -10000 and 100000"))
		}
	case "override":
		if in.AdjustmentValue < 0 {
			return httpx.Invalid(httpx.Field("adjustmentValue", "range", "override rates cannot be negative"))
		}
	}
	dow := 127
	if in.DaysOfWeek != nil {
		dow = *in.DaysOfWeek
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[SeasonalRule](m, c, http.StatusCreated, "seasonal rule",
		`INSERT INTO seasonal_rules (tenant_id, property_id, id, name, room_type_id, during, days_of_week, adjustment_kind,
		   adjustment_value, priority) VALUES ($1, $2, $3, $4, $5, daterange($6::date, $7::date), $8, $9, $10, $11)`,
		[]any{p.TenantID, prop.ID, id, in.Name, in.RoomTypeID, in.From, in.To, dow, in.AdjustmentKind, in.AdjustmentValue, in.Priority},
		seasonalRead, id)
}

func (m *Module) patchSeasonalRule(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "ruleId", "seasonal rule")
	if err != nil {
		return err
	}
	var in seasonalPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	return writeRow[SeasonalRule](m, c, http.StatusOK, "seasonal rule",
		`UPDATE seasonal_rules SET name = coalesce($3, name), priority = coalesce($4, priority), is_active = coalesce($5, is_active)
		 WHERE id = $1 AND property_id = $2`, []any{id, auth.PropertyFrom(c).ID, in.Name, in.Priority, in.IsActive}, seasonalRead, id)
}
