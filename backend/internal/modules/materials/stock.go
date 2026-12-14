package materials

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// StockBalance is one (location, material, lot) balance.
type StockBalance struct {
	BalanceID        uuid.UUID   `json:"balanceId"`
	PropertyID       uuid.UUID   `json:"propertyId"`
	MaterialID       uuid.UUID   `json:"materialId"`
	MaterialName     string      `json:"materialName"`
	SKU              string      `json:"sku"`
	BaseUnit         string      `json:"baseUnit"`
	LocationID       uuid.UUID   `json:"locationId"`
	LocationName     string      `json:"locationName"`
	LotCode          *string     `json:"lotCode"`
	ExpiresOn        *string     `json:"expiresOn"`
	Quantity         json.Number `json:"quantity"`
	ReorderThreshold json.Number `json:"reorderThreshold"`
	IsLowStock       bool        `json:"isLowStock"`
	UpdatedAt        time.Time   `json:"updatedAt"`
}

const balanceSelect = `
	SELECT b.id, b.property_id, m.id, m.name, m.sku, u.code, l.id, l.name, lt.lot_code, to_char(lt.expiry_date, 'YYYY-MM-DD'),
	       b.quantity::text, coalesce(th.min_quantity, 0)::text,
	       coalesce(th.min_quantity > 0 AND (SELECT sum(b2.quantity) FROM stock_balances b2
	                WHERE b2.property_id = b.property_id AND b2.material_id = b.material_id) < th.min_quantity, false),
	       b.updated_at
	FROM stock_balances b
	JOIN materials m ON m.id = b.material_id
	JOIN units u ON u.id = m.unit_id
	JOIN storage_locations l ON l.id = b.location_id
	LEFT JOIN material_lots lt ON lt.id = b.lot_id
	LEFT JOIN stock_thresholds th ON th.property_id = b.property_id AND th.material_id = b.material_id`

func scanBalance(r pgx.Row) (StockBalance, error) {
	var x StockBalance
	var qty, thr string
	err := r.Scan(&x.BalanceID, &x.PropertyID, &x.MaterialID, &x.MaterialName, &x.SKU, &x.BaseUnit, &x.LocationID, &x.LocationName,
		&x.LotCode, &x.ExpiresOn, &qty, &thr, &x.IsLowStock, &x.UpdatedAt)
	x.Quantity, x.ReorderThreshold = json.Number(TrimDecimal(qty)), json.Number(TrimDecimal(thr))
	return x, err
}

func (m *Module) listBalances(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	locationID, err := httpx.QueryUUID(c, "locationId")
	if err != nil {
		return err
	}
	materialID, err := httpx.QueryUUID(c, "materialId")
	if err != nil {
		return err
	}
	lowOnly := c.Query("lowStockOnly") == "true"
	var cur nameCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var items []StockBalance
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, balanceSelect+`
			WHERE b.property_id = $1 AND ($2::uuid IS NULL OR b.location_id = $2) AND ($3::uuid IS NULL OR b.material_id = $3)
			  AND ($4 = '' OR m.name ILIKE '%' || $4 || '%' OR m.sku ILIKE $4 || '%')
			  AND ($5::boolean = false OR (th.min_quantity > 0 AND (SELECT sum(b3.quantity) FROM stock_balances b3
			       WHERE b3.property_id = b.property_id AND b3.material_id = b.material_id) < th.min_quantity))
			  AND ($6::boolean = false OR (m.name, b.id) > ($7, $8))
			ORDER BY m.name, b.id LIMIT $9`, prop.ID, locationID, materialID, q, lowOnly, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StockBalance, error) { return scanBalance(r) })
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(x StockBalance) any { return nameCursor{x.MaterialName, x.BalanceID} }))
	return nil
}

// ---- Movements ----

type movementInput struct {
	MovementType   string      `json:"movementType" binding:"required,oneof=receipt consumption transfer adjustment waste"`
	MaterialID     uuid.UUID   `json:"materialId" binding:"required"`
	Quantity       json.Number `json:"quantity" binding:"required"`
	FromLocationID *uuid.UUID  `json:"fromLocationId"`
	ToLocationID   *uuid.UUID  `json:"toLocationId"`
	DepartmentID   *uuid.UUID  `json:"departmentId"`
	RoomID         *uuid.UUID  `json:"roomId"`
	SupplierID     *uuid.UUID  `json:"supplierId"`
	LotCode        *string     `json:"lotCode" binding:"omitempty,min=1,max=60"`
	ExpiresOn      *string     `json:"expiresOn" binding:"omitempty,date"`
	UnitCostMinor  *int64      `json:"unitCostMinor" binding:"omitempty,min=0,max=9007199254740991"`
	Reason         string      `json:"reason" binding:"max=500"`
}

// CreateMovementResponse is returned by POST stock-movements.
type CreateMovementResponse struct {
	MovementIDs     []uuid.UUID    `json:"movementIds"`
	UpdatedBalances []StockBalance `json:"updatedBalances"`
}

type materialRow struct {
	places int
	active bool
}

// createMovement records a stock movement. Every balance row of the material at the property is
// locked (after an advisory lock on property+material), balances are updated and ledger rows
// appended in one transaction, and a stock.low event is enqueued when the property total crosses
// below the reorder threshold.
func (m *Module) createMovement(c *gin.Context) error {
	var in movementInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.MovementType != TypeReceipt && (in.LotCode == nil) && in.ExpiresOn != nil {
		return httpx.Invalid(httpx.Field("expiresOn", "unexpected", "only applies to receipts with a lotCode"))
	}
	if in.MovementType != TypeReceipt && in.SupplierID != nil {
		return httpx.Invalid(httpx.Field("supplierId", "unexpected", "only applies to receipts"))
	}
	if (in.DepartmentID != nil || in.RoomID != nil) && in.MovementType != TypeConsumption && in.MovementType != TypeWaste {
		return httpx.Invalid(httpx.Field("departmentId", "unexpected", "attribution applies to consumption and waste"))
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	now := m.Clock.Now()
	group := ids.New()
	var resp CreateMovementResponse
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		resp = CreateMovementResponse{} // the transaction may be retried
		var mat materialRow
		if err := tx.QueryRow(ctx, `SELECT decimal_places, is_active FROM materials WHERE id = $1`, in.MaterialID).Scan(&mat.places, &mat.active); err != nil {
			if db.IsNoRows(err) {
				return httpx.Invalid(httpx.Field("materialId", "not_found", "material not found"))
			}
			return err
		}
		if !mat.active && in.MovementType == TypeReceipt {
			return httpx.Invalid(httpx.Field("materialId", "inactive", "material is inactive"))
		}
		qty, err := ParseQuantity(in.Quantity, mat.places)
		if err != nil {
			return httpx.Invalid(httpx.Field("quantity", "format", err.Error()))
		}
		legs, abs, err := PlanMovement(MovementSpec{Type: in.MovementType, Qty: qty, From: in.FromLocationID, To: in.ToLocationID, Reason: in.Reason})
		if err != nil {
			return err
		}
		if err := m.validateRefs(ctx, tx, prop.ID, legs, in); err != nil {
			return err
		}
		lotID, err := resolveLot(ctx, tx, p.TenantID, in)
		if err != nil {
			return err
		}
		// Serialise movements of this material at this property, then lock balance rows in id order.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text || ':' || $2::text, 0))`, prop.ID, in.MaterialID); err != nil {
			return err
		}
		sort.SliceStable(legs, func(i, j int) bool { return legs[i].LocationID.String() < legs[j].LocationID.String() })
		for _, l := range legs {
			if _, err := tx.Exec(ctx, `INSERT INTO stock_balances (tenant_id, property_id, id, location_id, material_id, lot_id)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`, p.TenantID, prop.ID, ids.New(), l.LocationID, in.MaterialID, lotID); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT id, location_id, lot_id, quantity::text FROM stock_balances
			WHERE property_id = $1 AND material_id = $2 ORDER BY id FOR UPDATE`, prop.ID, in.MaterialID)
		if err != nil {
			return err
		}
		type bal struct {
			id, loc uuid.UUID
			lot     *uuid.UUID
			qty     *big.Rat
		}
		var all []bal
		before := new(big.Rat)
		for rows.Next() {
			var b bal
			var q string
			if err := rows.Scan(&b.id, &b.loc, &b.lot, &q); err != nil {
				rows.Close()
				return err
			}
			b.qty = ratFromText(q)
			before.Add(before, b.qty)
			all = append(all, b)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		find := func(loc uuid.UUID) *bal {
			for i := range all {
				if all[i].loc == loc && sameLot(all[i].lot, lotID) {
					return &all[i]
				}
			}
			return nil
		}
		after := new(big.Rat).Set(before)
		bizDate := prop.BusinessDate(now)
		var touched []uuid.UUID
		for _, l := range legs {
			b := find(l.LocationID)
			if b == nil {
				return fmt.Errorf("balance row missing for location %s", l.LocationID)
			}
			next := new(big.Rat).Set(b.qty)
			if l.Direction > 0 {
				next.Add(next, abs)
			} else {
				next.Sub(next, abs)
			}
			if next.Sign() < 0 {
				return httpx.Conflict(httpx.CodeInsufficientStock, "insufficient stock at the source location").
					With("availableQuantity", json.Number(FormatQuantity(b.qty))).With("locationId", l.LocationID)
			}
			b.qty = next
			if l.Direction > 0 {
				after.Add(after, abs)
			} else {
				after.Sub(after, abs)
			}
			if _, err := tx.Exec(ctx, `UPDATE stock_balances SET quantity = $2::numeric, updated_at = now() WHERE id = $1`, b.id, FormatQuantity(next)); err != nil {
				return err
			}
			movID := ids.New()
			var supplier *uuid.UUID
			var cost *int64
			if l.Direction > 0 && l.DBType == "receipt" {
				supplier, cost = in.SupplierID, in.UnitCostMinor
			}
			var dept, room *uuid.UUID
			if l.Direction < 0 {
				dept, room = in.DepartmentID, in.RoomID
			}
			if _, err := tx.Exec(ctx, `INSERT INTO stock_movements (tenant_id, property_id, id, movement_group_id, movement_type, material_id,
				location_id, lot_id, quantity, direction, balance_after, department_id, room_id, supplier_id, unit_cost_minor, reason,
				business_date, actor_id, occurred_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::numeric, $10, $11::numeric, $12, $13, $14, $15, $16, $17, $18, $19)`,
				p.TenantID, prop.ID, movID, group, l.DBType, in.MaterialID, l.LocationID, lotID, FormatQuantity(abs), l.Direction,
				FormatQuantity(next), dept, room, supplier, cost, strings.TrimSpace(in.Reason), bizDate, p.IdentityID, now); err != nil {
				return err
			}
			resp.MovementIDs = append(resp.MovementIDs, movID)
			touched = append(touched, b.id)
		}
		var thrText *string
		if err := tx.QueryRow(ctx, `SELECT min_quantity::text FROM stock_thresholds WHERE property_id = $1 AND material_id = $2`,
			prop.ID, in.MaterialID).Scan(&thrText); err != nil && !db.IsNoRows(err) {
			return err
		}
		if thrText != nil {
			thr := ratFromText(*thrText)
			if CrossesBelow(before, after, thr) {
				if _, err := outbox.Enqueue(ctx, tx, p.TenantID, outbox.StockLow, "material", in.MaterialID, map[string]any{
					"propertyId": prop.ID, "materialId": in.MaterialID, "quantity": FormatQuantity(after),
					"threshold": FormatQuantity(thr), "movementGroupId": group}); err != nil {
					return err
				}
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "stock.movement_recorded", TargetType: "material", TargetID: in.MaterialID.String(), Reason: in.Reason,
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"movementType": in.MovementType, "quantity": FormatQuantity(qty),
				"movementGroupId": group, "fromLocationId": in.FromLocationID, "toLocationId": in.ToLocationID,
				"departmentId": in.DepartmentID, "roomId": in.RoomID}}); err != nil {
			return err
		}
		brows, err := tx.Query(ctx, balanceSelect+` WHERE b.id = ANY($1) ORDER BY l.name, b.id`, touched)
		if err != nil {
			return err
		}
		resp.UpdatedBalances, err = pgx.CollectRows(brows, func(r pgx.CollectableRow) (StockBalance, error) { return scanBalance(r) })
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, resp)
	return nil
}

func sameLot(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// validateRefs checks that locations, department, room, and supplier are visible and belong to
// this property (or tenant, for suppliers). Foreign or unknown IDs are field errors.
func (m *Module) validateRefs(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, legs []Leg, in movementInput) error {
	for _, l := range legs {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM storage_locations WHERE id = $1 AND property_id = $2)`, l.LocationID, propertyID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			field := "toLocationId"
			if l.Direction < 0 {
				field = "fromLocationId"
			}
			return httpx.Invalid(httpx.Field(field, "not_found", "storage location not found"))
		}
	}
	checks := []struct {
		id    *uuid.UUID
		sql   string
		field string
	}{
		{in.DepartmentID, `SELECT EXISTS (SELECT 1 FROM departments WHERE id = $1 AND property_id = $2)`, "departmentId"},
		{in.RoomID, `SELECT EXISTS (SELECT 1 FROM rooms WHERE id = $1 AND property_id = $2)`, "roomId"},
		{in.SupplierID, `SELECT EXISTS (SELECT 1 FROM suppliers WHERE id = $1 AND $2::uuid IS NOT NULL)`, "supplierId"},
	}
	for _, ch := range checks {
		if ch.id == nil {
			continue
		}
		var ok bool
		if err := tx.QueryRow(ctx, ch.sql, *ch.id, propertyID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.Invalid(httpx.Field(ch.field, "not_found", "not found"))
		}
	}
	return nil
}

// resolveLot returns the lot for a movement. Receipts create the lot when it is new; other
// movements must reference an existing lot. Without lotCode the un-lotted balance is used.
func resolveLot(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, in movementInput) (*uuid.UUID, error) {
	if in.LotCode == nil {
		return nil, nil
	}
	code := strings.TrimSpace(*in.LotCode)
	var id uuid.UUID
	if in.MovementType == TypeReceipt {
		var expiry *time.Time
		if in.ExpiresOn != nil {
			d, err := dates.Parse(*in.ExpiresOn)
			if err != nil {
				return nil, httpx.Invalid(httpx.Field("expiresOn", "date", "must be a date in YYYY-MM-DD format"))
			}
			expiry = &d
		}
		err := tx.QueryRow(ctx, `INSERT INTO material_lots (tenant_id, id, material_id, lot_code, expiry_date) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (material_id, lot_code) DO UPDATE SET expiry_date = coalesce(excluded.expiry_date, material_lots.expiry_date)
			RETURNING id`, tenantID, ids.New(), in.MaterialID, code, expiry).Scan(&id)
		return &id, err
	}
	err := tx.QueryRow(ctx, `SELECT id FROM material_lots WHERE material_id = $1 AND lot_code = $2`, in.MaterialID, code).Scan(&id)
	if db.IsNoRows(err) {
		return nil, httpx.Invalid(httpx.Field("lotCode", "not_found", "lot not found for this material"))
	}
	return &id, err
}

// StockMovement is a ledger entry; a transfer pair is presented as one row.
type StockMovement struct {
	MovementID       uuid.UUID   `json:"movementId"`
	MovementGroupID  uuid.UUID   `json:"movementGroupId"`
	PropertyID       uuid.UUID   `json:"propertyId"`
	MovementType     string      `json:"movementType"`
	MaterialID       uuid.UUID   `json:"materialId"`
	MaterialName     string      `json:"materialName"`
	BaseUnit         string      `json:"baseUnit"`
	QuantityDelta    json.Number `json:"quantityDelta"`
	FromLocationID   *uuid.UUID  `json:"fromLocationId"`
	FromLocationName *string     `json:"fromLocationName"`
	ToLocationID     *uuid.UUID  `json:"toLocationId"`
	ToLocationName   *string     `json:"toLocationName"`
	DepartmentID     *uuid.UUID  `json:"departmentId"`
	DepartmentName   *string     `json:"departmentName"`
	RoomID           *uuid.UUID  `json:"roomId"`
	RoomNumber       *string     `json:"roomNumber"`
	LotCode          *string     `json:"lotCode"`
	Reason           *string     `json:"reason"`
	ActorEmail       *string     `json:"actorEmail"`
	BusinessDate     string      `json:"businessDate"`
	OccurredAt       time.Time   `json:"occurredAt"`
}

type movementCursor struct {
	At time.Time `json:"at"`
	ID uuid.UUID `json:"id"`
}

func (m *Module) listMovements(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	materialID, err := httpx.QueryUUID(c, "materialId")
	if err != nil {
		return err
	}
	mt, err := httpx.QueryEnum(c, "movementType", TypeReceipt, TypeConsumption, TypeTransfer, TypeAdjustment, TypeWaste)
	if err != nil {
		return err
	}
	var cur movementCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	types := DBTypes(mt)
	if types == nil {
		types = []string{} // NULL would make cardinality() NULL
	}
	var items []StockMovement
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT s.id, s.movement_group_id, s.property_id, s.movement_type, s.material_id, mat.name, u.code,
			       s.quantity::text, s.direction, s.location_id, l.name, ti.location_id, tl.name,
			       s.department_id, d.name, s.room_id, r.number, lt.lot_code, nullif(s.reason, ''), i.email,
			       to_char(s.business_date, 'YYYY-MM-DD'), s.occurred_at
			FROM stock_movements s
			JOIN materials mat ON mat.id = s.material_id
			JOIN units u ON u.id = mat.unit_id
			JOIN storage_locations l ON l.id = s.location_id
			LEFT JOIN stock_movements ti ON s.movement_type = 'transfer_out' AND ti.movement_group_id = s.movement_group_id
			     AND ti.movement_type = 'transfer_in'
			LEFT JOIN storage_locations tl ON tl.id = ti.location_id
			LEFT JOIN departments d ON d.id = s.department_id
			LEFT JOIN rooms r ON r.id = s.room_id
			LEFT JOIN material_lots lt ON lt.id = s.lot_id
			LEFT JOIN identities i ON i.id = s.actor_id
			WHERE s.property_id = $1 AND s.movement_type <> 'transfer_in'
			  AND ($2::uuid IS NULL OR s.material_id = $2)
			  AND (cardinality($3::text[]) = 0 OR s.movement_type = ANY($3))
			  AND ($4::boolean = false OR (s.occurred_at, s.id) < ($5, $6))
			ORDER BY s.occurred_at DESC, s.id DESC LIMIT $7`, prop.ID, materialID, types, has, cur.At, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StockMovement, error) {
			var x StockMovement
			var dbType, qty string
			var dir int
			var locID, toID *uuid.UUID
			var locName, toName *string
			if err := r.Scan(&x.MovementID, &x.MovementGroupID, &x.PropertyID, &dbType, &x.MaterialID, &x.MaterialName, &x.BaseUnit,
				&qty, &dir, &locID, &locName, &toID, &toName, &x.DepartmentID, &x.DepartmentName, &x.RoomID, &x.RoomNumber,
				&x.LotCode, &x.Reason, &x.ActorEmail, &x.BusinessDate, &x.OccurredAt); err != nil {
				return x, err
			}
			x.MovementType = ContractType(dbType)
			q := TrimDecimal(qty)
			switch {
			case dbType == "transfer_out":
				x.QuantityDelta = json.Number(q)
				x.FromLocationID, x.FromLocationName, x.ToLocationID, x.ToLocationName = locID, locName, toID, toName
			case dir < 0:
				x.QuantityDelta = json.Number("-" + q)
				x.FromLocationID, x.FromLocationName = locID, locName
			default:
				x.QuantityDelta = json.Number(q)
				x.ToLocationID, x.ToLocationName = locID, locName
			}
			return x, nil
		})
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(x StockMovement) any { return movementCursor{x.OccurredAt, x.MovementID} }))
	return nil
}

// LowStockAlert is a material whose committed property total is below its reorder threshold.
type LowStockAlert struct {
	AlertID          uuid.UUID   `json:"alertId"`
	PropertyID       uuid.UUID   `json:"propertyId"`
	MaterialID       uuid.UUID   `json:"materialId"`
	MaterialName     string      `json:"materialName"`
	SKU              string      `json:"sku"`
	BaseUnit         string      `json:"baseUnit"`
	CurrentQuantity  json.Number `json:"currentQuantity"`
	ReorderThreshold json.Number `json:"reorderThreshold"`
	LocationName     *string     `json:"locationName"`
	TriggeredAt      time.Time   `json:"triggeredAt"`
}

func (m *Module) lowStockAlerts(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	now := m.Clock.Now()
	var items []LowStockAlert
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT m.id, m.name, m.sku, u.code, coalesce(tot.qty, 0)::text, th.min_quantity::text, ev.id, ev.created_at
			FROM stock_thresholds th
			JOIN materials m ON m.id = th.material_id
			JOIN units u ON u.id = m.unit_id
			LEFT JOIN LATERAL (SELECT sum(b.quantity) AS qty FROM stock_balances b
			                   WHERE b.property_id = th.property_id AND b.material_id = th.material_id) tot ON true
			LEFT JOIN LATERAL (SELECT o.id, o.created_at FROM outbox_events o
			                   WHERE o.event_type = 'stock.low' AND o.aggregate_id = th.material_id
			                     AND o.payload->>'propertyId' = th.property_id::text
			                   ORDER BY o.created_at DESC, o.id DESC LIMIT 1) ev ON true
			WHERE th.property_id = $1 AND th.min_quantity > 0 AND m.is_active AND coalesce(tot.qty, 0) < th.min_quantity
			ORDER BY m.name, m.id`, prop.ID)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LowStockAlert, error) {
			var x LowStockAlert
			var qty, thr string
			var evID *uuid.UUID
			var evAt *time.Time
			if err := r.Scan(&x.MaterialID, &x.MaterialName, &x.SKU, &x.BaseUnit, &qty, &thr, &evID, &evAt); err != nil {
				return x, err
			}
			x.PropertyID, x.CurrentQuantity, x.ReorderThreshold = prop.ID, json.Number(TrimDecimal(qty)), json.Number(TrimDecimal(thr))
			x.AlertID, x.TriggeredAt = x.MaterialID, now
			if evID != nil {
				x.AlertID, x.TriggeredAt = *evID, *evAt
			}
			return x, nil
		})
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, 10000, func(LowStockAlert) any { return nil }))
	return nil
}
