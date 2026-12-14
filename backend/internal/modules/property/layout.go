package property

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// listRows runs a property-scoped query ($1 = property id) and returns {items, nextCursor: null}.
func listRows[T any](m *Module, c *gin.Context, sql string, args ...any) error {
	prop := auth.PropertyFrom(c)
	items := []T{}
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
	if items == nil {
		items = []T{}
	}
	c.JSON(http.StatusOK, httpx.List[T]{Items: items})
	return nil
}

// readOne reads one row by id ($1) with extra args, mapping no rows to 404.
func readOne[T any](ctx context.Context, tx pgx.Tx, what, sql string, args ...any) (T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		var zero T
		return zero, err
	}
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
	if db.IsNoRows(err) {
		return out, httpx.NotFound(what)
	}
	return out, err
}

// writeRow executes a mutation then reads back one row, mapping "no row" to 404 and unique
// violations to 409.
func writeRow[T any](m *Module, c *gin.Context, status int, what, mutation string, margs []any, read string, rargs ...any) error {
	var out T
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, mutation, margs...)
		if err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a "+what+" with the same code or number already exists")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound(what)
		}
		out, err = readOne[T](ctx, tx, what, read, rargs...)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+auth.PropertyFrom(c).ID.String())
	c.JSON(status, out)
	return nil
}

func upper(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

// ---- Buildings and floors ----

// Building is a building of a property.
type Building struct {
	BuildingID uuid.UUID `json:"buildingId"`
	PropertyID uuid.UUID `json:"propertyId"`
	Name       string    `json:"name"`
	Code       string    `json:"code"`
}

type buildingInput struct {
	Name string `json:"name" binding:"required,min=1,max=120"`
	Code string `json:"code" binding:"required,min=1,max=16,alphanum"`
}

type buildingPatch struct {
	Name *string `json:"name" binding:"omitempty,min=1,max=120"`
	Code *string `json:"code" binding:"omitempty,min=1,max=16,alphanum"`
}

const buildingRead = `SELECT id, property_id, name, code FROM buildings WHERE id = $1`

func (m *Module) listBuildings(c *gin.Context) error {
	return listRows[Building](m, c, `SELECT id, property_id, name, code FROM buildings WHERE property_id = $1 ORDER BY code, id`)
}

func (m *Module) createBuilding(c *gin.Context) error {
	var in buildingInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[Building](m, c, http.StatusCreated, "building",
		`INSERT INTO buildings (tenant_id, property_id, id, name, code) VALUES ($1, $2, $3, $4, $5)`,
		[]any{p.TenantID, prop.ID, id, in.Name, upper(in.Code)}, buildingRead, id)
}

func (m *Module) patchBuilding(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "buildingId", "building")
	if err != nil {
		return err
	}
	var in buildingPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	var code *string
	if in.Code != nil {
		u := upper(*in.Code)
		code = &u
	}
	return writeRow[Building](m, c, http.StatusOK, "building",
		`UPDATE buildings SET name = coalesce($3, name), code = coalesce($4, code) WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Name, code}, buildingRead, id)
}

// Floor is a floor of a building.
type Floor struct {
	FloorID     uuid.UUID `json:"floorId"`
	BuildingID  uuid.UUID `json:"buildingId"`
	PropertyID  uuid.UUID `json:"propertyId"`
	Name        string    `json:"name"`
	LevelNumber int       `json:"levelNumber"`
}

type floorInput struct {
	BuildingID  uuid.UUID `json:"buildingId" binding:"required"`
	Name        string    `json:"name" binding:"required,min=1,max=120"`
	LevelNumber int       `json:"levelNumber" binding:"min=-10,max=300"`
}

type floorPatch struct {
	Name        *string `json:"name" binding:"omitempty,min=1,max=120"`
	LevelNumber *int    `json:"levelNumber" binding:"omitempty,min=-10,max=300"`
}

const floorRead = `SELECT id, building_id, property_id, name, level FROM floors WHERE id = $1`

func (m *Module) listFloors(c *gin.Context) error {
	b, err := httpx.QueryUUID(c, "buildingId")
	if err != nil {
		return err
	}
	return listRows[Floor](m, c, `SELECT id, building_id, property_id, name, level FROM floors WHERE property_id = $1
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
		[]any{p.TenantID, prop.ID, in.BuildingID, id, in.LevelNumber, in.Name}, floorRead, id)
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
		[]any{id, auth.PropertyFrom(c).ID, in.LevelNumber, in.Name}, floorRead, id)
}

// ---- Room types ----

// RoomType is a sellable room category; maxAdults onward are backend extras.
type RoomType struct {
	RoomTypeID   uuid.UUID   `json:"roomTypeId"`
	PropertyID   uuid.UUID   `json:"propertyId"`
	Name         string      `json:"name"`
	Code         string      `json:"code"`
	Description  string      `json:"description"`
	MaxOccupancy int         `json:"maxOccupancy"`
	BaseRate     money.Money `json:"baseRate"`
	Amenities    []string    `json:"amenities"`
	MaxAdults    int         `json:"maxAdults"`
	MaxChildren  int         `json:"maxChildren"`
	IsPublished  bool        `json:"isPublished"`
	RoomCount    int         `json:"roomCount"`
}

const roomTypeCols = `rt.id, rt.property_id, rt.name, rt.code, rt.description, rt.max_occupancy,
	jsonb_build_object('amountMinor', rt.base_rate_minor, 'currency', p.currency), rt.amenities, rt.max_adults, rt.max_children,
	rt.is_published, (SELECT count(*) FROM rooms r WHERE r.room_type_id = rt.id AND r.is_active)::int`
const roomTypeRead = `SELECT ` + roomTypeCols + ` FROM room_types rt JOIN properties p ON p.id = rt.property_id WHERE rt.id = $1`

type roomTypeInput struct {
	Name          string   `json:"name" binding:"required,min=1,max=120"`
	Code          string   `json:"code" binding:"required,min=1,max=16"`
	Description   string   `json:"description" binding:"max=5000"`
	MaxOccupancy  int      `json:"maxOccupancy" binding:"required,min=1,max=40"`
	BaseRateMinor int64    `json:"baseRateMinor" binding:"min=0,max=100000000000"`
	Currency      string   `json:"currency" binding:"required,currency"`
	Amenities     []string `json:"amenities" binding:"max=50,dive,min=1,max=60"`
	MaxAdults     *int     `json:"maxAdults" binding:"omitempty,min=1,max=20"`
	MaxChildren   *int     `json:"maxChildren" binding:"omitempty,min=0,max=20"`
	IsPublished   *bool    `json:"isPublished"`
}

type roomTypePatch struct {
	Name          *string   `json:"name" binding:"omitempty,min=1,max=120"`
	Description   *string   `json:"description" binding:"omitempty,max=5000"`
	MaxOccupancy  *int      `json:"maxOccupancy" binding:"omitempty,min=1,max=40"`
	BaseRateMinor *int64    `json:"baseRateMinor" binding:"omitempty,min=0,max=100000000000"`
	Currency      *string   `json:"currency" binding:"omitempty,currency"`
	Amenities     *[]string `json:"amenities" binding:"omitempty,max=50,dive,min=1,max=60"`
	MaxAdults     *int      `json:"maxAdults" binding:"omitempty,min=1,max=20"`
	MaxChildren   *int      `json:"maxChildren" binding:"omitempty,min=0,max=20"`
	IsPublished   *bool     `json:"isPublished"`
}

func currencyMatches(c *gin.Context, cur *string) error {
	if cur != nil && *cur != auth.PropertyFrom(c).Currency {
		return httpx.Invalid(httpx.Field("currency", "currency_mismatch", "must be the property currency "+auth.PropertyFrom(c).Currency))
	}
	return nil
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
	if err := currencyMatches(c, &in.Currency); err != nil {
		return err
	}
	if in.Amenities == nil {
		in.Amenities = []string{}
	}
	// Without explicit limits any mix of adults and children up to maxOccupancy is allowed.
	adults, children := in.MaxOccupancy, in.MaxOccupancy-1
	if in.MaxAdults != nil {
		adults = *in.MaxAdults
	}
	if in.MaxChildren != nil {
		children = *in.MaxChildren
	}
	if adults > in.MaxOccupancy {
		return httpx.Invalid(httpx.Field("maxAdults", "range", "cannot exceed maxOccupancy"))
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[RoomType](m, c, http.StatusCreated, "room type",
		`INSERT INTO room_types (tenant_id, property_id, id, code, name, description, max_adults, max_children, max_occupancy,
		   base_rate_minor, amenities, is_published) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, coalesce($12, true))`,
		[]any{p.TenantID, prop.ID, id, upper(in.Code), in.Name, in.Description, adults, min(children, 20), in.MaxOccupancy,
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
	if err := currencyMatches(c, in.Currency); err != nil {
		return err
	}
	return writeRow[RoomType](m, c, http.StatusOK, "room type",
		`UPDATE room_types SET name = coalesce($3, name), description = coalesce($4, description),
		   max_adults = least(coalesce($5, max_adults), coalesce($7, max_occupancy)), max_children = coalesce($6, max_children),
		   max_occupancy = coalesce($7, max_occupancy), base_rate_minor = coalesce($8, base_rate_minor),
		   amenities = coalesce($9, amenities), is_published = coalesce($10, is_published)
		 WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Name, in.Description, in.MaxAdults, in.MaxChildren, in.MaxOccupancy,
			in.BaseRateMinor, in.Amenities, in.IsPublished}, roomTypeRead, id)
}

// ---- Rooms ----

// Room is a physical room. operationalStatus is derived for the property-local business date:
// an active block covering today wins, then housekeeping (dirty/cleaning → cleaning), else available.
type Room struct {
	RoomID             uuid.UUID  `json:"roomId"`
	PropertyID         uuid.UUID  `json:"propertyId"`
	RoomTypeID         uuid.UUID  `json:"roomTypeId"`
	RoomTypeName       string     `json:"roomTypeName"`
	BuildingID         *uuid.UUID `json:"buildingId"`
	FloorID            *uuid.UUID `json:"floorId"`
	RoomNumber         string     `json:"roomNumber"`
	OperationalStatus  string     `json:"operationalStatus"`
	Notes              *string    `json:"notes"`
	HousekeepingStatus string     `json:"housekeepingStatus"`
	IsActive           bool       `json:"isActive"`
}

// OperationalStatusSQL derives operational status for room alias r on business date $today.
func OperationalStatusSQL(today string) string {
	return `coalesce((SELECT b.kind FROM room_blocks b WHERE b.room_id = r.id AND b.status = 'active' AND b.during @> ` + today + `::date
	         ORDER BY b.kind DESC LIMIT 1),
	        CASE WHEN r.housekeeping_status IN ('dirty', 'cleaning') THEN 'cleaning' ELSE 'available' END)`
}

var roomCols = `r.id, r.property_id, r.room_type_id, rt.name, coalesce(r.building_id, f.building_id) AS building_id, r.floor_id, r.number, ` +
	OperationalStatusSQL("$2") + ` AS operational_status, nullif(r.notes, '') AS notes, r.housekeeping_status, r.is_active`

const roomFrom = ` FROM rooms r JOIN room_types rt ON rt.id = r.room_type_id LEFT JOIN floors f ON f.id = r.floor_id`

var roomRead = `SELECT ` + roomCols + roomFrom + ` WHERE r.id = $1`

func (m *Module) today(c *gin.Context) time.Time {
	return auth.PropertyFrom(c).BusinessDate(m.Clock.Now())
}

type roomInput struct {
	RoomTypeID uuid.UUID  `json:"roomTypeId" binding:"required"`
	RoomNumber string     `json:"roomNumber" binding:"required,min=1,max=20"`
	BuildingID *uuid.UUID `json:"buildingId"`
	FloorID    *uuid.UUID `json:"floorId"`
	Notes      string     `json:"notes" binding:"max=2000"`
}

type roomPatch struct {
	RoomNumber *string    `json:"roomNumber" binding:"omitempty,min=1,max=20"`
	RoomTypeID *uuid.UUID `json:"roomTypeId"`
	BuildingID *uuid.UUID `json:"buildingId"`
	FloorID    *uuid.UUID `json:"floorId"`
	IsActive   *bool      `json:"isActive"`
	Notes      *string    `json:"notes" binding:"omitempty,max=2000"`
}

func (m *Module) listRooms(c *gin.Context) error {
	rt, err := httpx.QueryUUID(c, "roomTypeId")
	if err != nil {
		return err
	}
	status, err := httpx.QueryEnum(c, "operationalStatus", "available", "cleaning", "maintenance", "out_of_service")
	if err != nil {
		return err
	}
	return listRows[Room](m, c, `SELECT * FROM (SELECT `+roomCols+roomFrom+`
		WHERE r.property_id = $1 AND ($3::uuid IS NULL OR r.room_type_id = $3)) x
		WHERE ($4 = '' OR x.operational_status = $4) ORDER BY x.number`, m.today(c), rt, status)
}

// checkFloorBuilding ensures a floor belongs to the given building (when both are set).
func checkFloorBuilding(ctx context.Context, tx pgx.Tx, floorID, buildingID *uuid.UUID) error {
	if floorID == nil || buildingID == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM floors WHERE id = $1 AND building_id = $2)`, *floorID, *buildingID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid(httpx.Field("floorId", "mismatch", "floor does not belong to the building"))
	}
	return nil
}

func (m *Module) createRoom(c *gin.Context) error {
	var in roomInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	if err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		return checkFloorBuilding(ctx, tx, in.FloorID, in.BuildingID)
	}); err != nil {
		return err
	}
	return writeRow[Room](m, c, http.StatusCreated, "room",
		`INSERT INTO rooms (tenant_id, property_id, id, room_type_id, building_id, floor_id, number, notes)
		 VALUES ($1, $2, $3, $4, coalesce($5, (SELECT building_id FROM floors WHERE id = $6)), $6, $7, $8)`,
		[]any{p.TenantID, prop.ID, id, in.RoomTypeID, in.BuildingID, in.FloorID, strings.TrimSpace(in.RoomNumber), in.Notes},
		roomRead, id, m.today(c))
}

// patchRoom edits a room. Changing the room type or deactivating a room with current or future
// blocking allocations is refused, because those stays were sold against the current configuration.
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
	today := m.today(c)
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		if err := checkFloorBuilding(ctx, tx, in.FloorID, in.BuildingID); err != nil {
			return err
		}
		if in.RoomTypeID == nil && (in.IsActive == nil || *in.IsActive) {
			return nil
		}
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_allocations WHERE room_id = $1
			AND status IN ('held', 'confirmed', 'in_house') AND upper(stay) > $2)`, id, today).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return httpx.Conflict("ROOM_HAS_ALLOCATIONS", "the room has current or future allocations; transfer them first")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return writeRow[Room](m, c, http.StatusOK, "room",
		`UPDATE rooms SET number = coalesce($3, number), room_type_id = coalesce($4, room_type_id),
		   building_id = coalesce($5, building_id), floor_id = coalesce($6, floor_id), is_active = coalesce($7, is_active),
		   notes = coalesce($8, notes) WHERE id = $1 AND property_id = $2`,
		[]any{id, prop.ID, in.RoomNumber, in.RoomTypeID, in.BuildingID, in.FloorID, in.IsActive, in.Notes}, roomRead, id, today)
}

// ---- Rate plans ----

// RatePlan is a priced plan for a room type; isPublic is a backend extra.
type RatePlan struct {
	RatePlanID  uuid.UUID   `json:"ratePlanId"`
	PropertyID  uuid.UUID   `json:"propertyId"`
	RoomTypeID  uuid.UUID   `json:"roomTypeId"`
	Name        string      `json:"name"`
	Code        string      `json:"code"`
	NightlyRate money.Money `json:"nightlyRate"`
	Refundable  bool        `json:"refundable"`
	Active      bool        `json:"active"`
	IsPublic    bool        `json:"isPublic"`
}

const ratePlanCols = `rp.id, rp.property_id, rp.room_type_id, rp.name, rp.code,
	jsonb_build_object('amountMinor', rp.nightly_rate_minor, 'currency', p.currency), rp.refundable, rp.is_active, rp.is_public`
const ratePlanRead = `SELECT ` + ratePlanCols + ` FROM rate_plans rp JOIN properties p ON p.id = rp.property_id WHERE rp.id = $1`

type ratePlanInput struct {
	RoomTypeID       uuid.UUID `json:"roomTypeId" binding:"required"`
	Name             string    `json:"name" binding:"required,min=1,max=120"`
	Code             string    `json:"code" binding:"required,min=1,max=24"`
	NightlyRateMinor int64     `json:"nightlyRateMinor" binding:"min=0,max=100000000000"`
	Currency         string    `json:"currency" binding:"required,currency"`
	Refundable       *bool     `json:"refundable"`
	IsPublic         *bool     `json:"isPublic"`
}

type ratePlanPatch struct {
	Name             *string `json:"name" binding:"omitempty,min=1,max=120"`
	NightlyRateMinor *int64  `json:"nightlyRateMinor" binding:"omitempty,min=0,max=100000000000"`
	Currency         *string `json:"currency" binding:"omitempty,currency"`
	Refundable       *bool   `json:"refundable"`
	Active           *bool   `json:"active"`
	IsPublic         *bool   `json:"isPublic"`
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
	if err := currencyMatches(c, &in.Currency); err != nil {
		return err
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	return writeRow[RatePlan](m, c, http.StatusCreated, "rate plan",
		`INSERT INTO rate_plans (tenant_id, property_id, id, room_type_id, code, name, nightly_rate_minor, refundable, is_public)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, coalesce($8, true), coalesce($9, true))`,
		[]any{p.TenantID, prop.ID, id, in.RoomTypeID, upper(in.Code), in.Name, in.NightlyRateMinor, in.Refundable, in.IsPublic}, ratePlanRead, id)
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
	if err := currencyMatches(c, in.Currency); err != nil {
		return err
	}
	return writeRow[RatePlan](m, c, http.StatusOK, "rate plan",
		`UPDATE rate_plans SET name = coalesce($3, name), nightly_rate_minor = coalesce($4, nightly_rate_minor),
		   refundable = coalesce($5, refundable), is_active = coalesce($6, is_active), is_public = coalesce($7, is_public)
		 WHERE id = $1 AND property_id = $2`,
		[]any{id, auth.PropertyFrom(c).ID, in.Name, in.NightlyRateMinor, in.Refundable, in.Active, in.IsPublic}, ratePlanRead, id)
}

// ---- Seasonal rules ----

// SeasonalRule adjusts nightly rates for stay nights in [startDate, endDate) (endDate exclusive).
// adjustmentType "percentage" takes a percent (12.5 = +12.5%, negative for reductions);
// "fixed_minor" adds minor units; "override_minor" (extra) replaces the rate.
type SeasonalRule struct {
	SeasonalRuleID  uuid.UUID  `json:"seasonalRuleId"`
	PropertyID      uuid.UUID  `json:"propertyId"`
	RatePlanID      *uuid.UUID `json:"ratePlanId"`
	RoomTypeID      *uuid.UUID `json:"roomTypeId"`
	Name            string     `json:"name"`
	StartDate       string     `json:"startDate"`
	EndDate         string     `json:"endDate"`
	AdjustmentType  string     `json:"adjustmentType"`
	AdjustmentValue float64    `json:"adjustmentValue"`
	DaysOfWeek      int        `json:"daysOfWeek"`
	Priority        int        `json:"priority"`
	Active          bool       `json:"active"`
}

const seasonalCols = `id, property_id, rate_plan_id, room_type_id, name, to_char(lower(during), 'YYYY-MM-DD'),
	to_char(upper(during), 'YYYY-MM-DD'),
	CASE adjustment_kind WHEN 'percent' THEN 'percentage' WHEN 'amount' THEN 'fixed_minor' ELSE 'override_minor' END,
	CASE adjustment_kind WHEN 'percent' THEN adjustment_value / 100.0 ELSE adjustment_value END::float8,
	days_of_week, priority, is_active`
const seasonalRead = `SELECT ` + seasonalCols + ` FROM seasonal_rules WHERE id = $1`

type seasonalInput struct {
	Name            string     `json:"name" binding:"required,min=1,max=120"`
	RoomTypeID      *uuid.UUID `json:"roomTypeId"`
	RatePlanID      *uuid.UUID `json:"ratePlanId"`
	StartDate       string     `json:"startDate" binding:"required,date"`
	EndDate         string     `json:"endDate" binding:"required,date"`
	AdjustmentType  string     `json:"adjustmentType" binding:"required,oneof=percentage fixed_minor override_minor"`
	AdjustmentValue float64    `json:"adjustmentValue"`
	DaysOfWeek      *int       `json:"daysOfWeek" binding:"omitempty,min=1,max=127"`
	Priority        int        `json:"priority" binding:"min=-1000,max=1000"`
}

type seasonalPatch struct {
	Name     *string `json:"name" binding:"omitempty,min=1,max=120"`
	Priority *int    `json:"priority" binding:"omitempty,min=-1000,max=1000"`
	Active   *bool   `json:"active"`
}

// SeasonalAdjustment converts a contract adjustment to the stored kind and integer value.
func SeasonalAdjustment(kind string, value float64) (string, int64, error) {
	switch kind {
	case "percentage":
		bps := math.Round(value * 100)
		if bps < -10000 || bps > 100000 {
			return "", 0, httpx.Invalid(httpx.Field("adjustmentValue", "range", "percentage must be between -100 and 1000"))
		}
		return "percent", int64(bps), nil
	case "fixed_minor", "override_minor":
		if value != math.Trunc(value) || math.Abs(value) > 1e11 {
			return "", 0, httpx.Invalid(httpx.Field("adjustmentValue", "integer", "must be a whole number of minor units"))
		}
		if kind == "override_minor" {
			if value < 0 {
				return "", 0, httpx.Invalid(httpx.Field("adjustmentValue", "range", "override rates cannot be negative"))
			}
			return "override", int64(value), nil
		}
		return "amount", int64(value), nil
	}
	return "", 0, httpx.Invalid(httpx.Field("adjustmentType", "oneof", "must be percentage or fixed_minor"))
}

func (m *Module) listSeasonalRules(c *gin.Context) error {
	return listRows[SeasonalRule](m, c, `SELECT `+seasonalCols+` FROM seasonal_rules WHERE property_id = $1 ORDER BY lower(during), priority DESC`)
}

func (m *Module) createSeasonalRule(c *gin.Context) error {
	var in seasonalInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	start, _ := dates.Parse(in.StartDate)
	end, _ := dates.Parse(in.EndDate)
	if !end.After(start) {
		return httpx.Invalid(httpx.Field("endDate", "range", "must be after startDate (endDate is exclusive)"))
	}
	kind, value, err := SeasonalAdjustment(in.AdjustmentType, in.AdjustmentValue)
	if err != nil {
		return err
	}
	dow := 127
	if in.DaysOfWeek != nil {
		dow = *in.DaysOfWeek
	}
	p, prop, id := auth.FromContext(c), auth.PropertyFrom(c), ids.New()
	if in.RatePlanID != nil {
		// A plan-scoped rule applies to that plan's room type.
		err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
			var rt uuid.UUID
			if err := tx.QueryRow(ctx, `SELECT room_type_id FROM rate_plans WHERE id = $1 AND property_id = $2`, *in.RatePlanID, prop.ID).Scan(&rt); err != nil {
				if db.IsNoRows(err) {
					return httpx.Invalid(httpx.Field("ratePlanId", "not_found", "rate plan not found"))
				}
				return err
			}
			if in.RoomTypeID != nil && *in.RoomTypeID != rt {
				return httpx.Invalid(httpx.Field("roomTypeId", "mismatch", "does not match the rate plan's room type"))
			}
			in.RoomTypeID = &rt
			return nil
		})
		if err != nil {
			return err
		}
	}
	return writeRow[SeasonalRule](m, c, http.StatusCreated, "seasonal rule",
		`INSERT INTO seasonal_rules (tenant_id, property_id, id, name, room_type_id, rate_plan_id, during, days_of_week, adjustment_kind,
		   adjustment_value, priority) VALUES ($1, $2, $3, $4, $5, $6, daterange($7::date, $8::date), $9, $10, $11, $12)`,
		[]any{p.TenantID, prop.ID, id, in.Name, in.RoomTypeID, in.RatePlanID, in.StartDate, in.EndDate, dow, kind, value, in.Priority},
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
		 WHERE id = $1 AND property_id = $2`, []any{id, auth.PropertyFrom(c).ID, in.Name, in.Priority, in.Active}, seasonalRead, id)
}
