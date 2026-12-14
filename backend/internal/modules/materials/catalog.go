package materials

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// The material catalogue, units, categories, and suppliers are tenant-wide; thresholds, storage
// locations, departments, balances, and movements belong to a property. Catalogue routes are
// mounted under the property for the portal, and per-property values (reorderThreshold) are
// read and written for that property.

func (m *Module) inTx(c *gin.Context, fn db.TxFunc) error {
	return m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), fn)
}

// MaterialItem is the catalogue view for one property.
type MaterialItem struct {
	MaterialID       uuid.UUID   `json:"materialId"`
	PropertyID       uuid.UUID   `json:"propertyId"`
	SKU              string      `json:"sku"`
	Name             string      `json:"name"`
	CategoryName     string      `json:"categoryName"`
	BaseUnit         string      `json:"baseUnit"`
	DecimalPlaces    int         `json:"decimalPlaces"`
	ReorderThreshold json.Number `json:"reorderThreshold"`
	SupplierID       *uuid.UUID  `json:"supplierId"`
	SupplierName     *string     `json:"supplierName"`
	Active           bool        `json:"active"`
}

const materialSelect = `
	SELECT m.id, $1::uuid, m.sku, m.name, coalesce(c.name, ''), u.code, m.decimal_places,
	       coalesce(t.min_quantity, 0)::text, m.default_supplier_id, s.name, m.is_active
	FROM materials m
	JOIN units u ON u.id = m.unit_id
	LEFT JOIN material_categories c ON c.id = m.category_id
	LEFT JOIN suppliers s ON s.id = m.default_supplier_id
	LEFT JOIN stock_thresholds t ON t.material_id = m.id AND t.property_id = $1`

func scanMaterial(r pgx.Row) (MaterialItem, error) {
	var x MaterialItem
	var thr string
	err := r.Scan(&x.MaterialID, &x.PropertyID, &x.SKU, &x.Name, &x.CategoryName, &x.BaseUnit, &x.DecimalPlaces,
		&thr, &x.SupplierID, &x.SupplierName, &x.Active)
	x.ReorderThreshold = json.Number(TrimDecimal(thr))
	return x, err
}

type nameCursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"id"`
}

func (m *Module) listMaterials(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	var cur nameCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var items []MaterialItem
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, materialSelect+`
			WHERE ($2 = '' OR m.name ILIKE '%' || $2 || '%' OR m.sku ILIKE $2 || '%')
			  AND ($3::boolean = false OR (m.name, m.id) > ($4, $5))
			ORDER BY m.name, m.id LIMIT $6`, prop.ID, q, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (MaterialItem, error) { return scanMaterial(r) })
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(x MaterialItem) any { return nameCursor{x.Name, x.MaterialID} }))
	return nil
}

type materialInput struct {
	SKU              string      `json:"sku" binding:"required,min=1,max=32"`
	Name             string      `json:"name" binding:"required,min=1,max=120"`
	CategoryName     string      `json:"categoryName" binding:"max=80"`
	BaseUnit         string      `json:"baseUnit" binding:"required,min=1,max=60"`
	ReorderThreshold json.Number `json:"reorderThreshold"`
	SupplierID       *uuid.UUID  `json:"supplierId"`
	DecimalPlaces    *int        `json:"decimalPlaces" binding:"omitempty,min=0,max=6"`
}

func upsertCategory(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, name string) (*uuid.UUID, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO material_categories (tenant_id, id, name) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, name) DO UPDATE SET name = excluded.name RETURNING id`, tenantID, ids.New(), name).Scan(&id)
	return &id, err
}

func upsertUnit(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, display string) (uuid.UUID, error) {
	code, ok := NormalizeUnitCode(display)
	if !ok {
		return uuid.Nil, httpx.Invalid(httpx.Field("baseUnit", "format", "must start with a letter and use letters, digits, spaces, or underscores (max 16)"))
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO units (tenant_id, id, code, name) VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, code) DO UPDATE SET code = excluded.code RETURNING id`, tenantID, ids.New(), code, strings.TrimSpace(display)).Scan(&id)
	return id, err
}

func checkSupplier(ctx context.Context, tx pgx.Tx, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM suppliers WHERE id = $1)`, *id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid(httpx.Field("supplierId", "not_found", "supplier not found"))
	}
	return nil
}

func setThreshold(ctx context.Context, tx pgx.Tx, tenantID, propertyID, materialID uuid.UUID, n json.Number, places int) error {
	if n == "" {
		return nil
	}
	q, err := ParseQuantity(n, places)
	if err != nil {
		return httpx.Invalid(httpx.Field("reorderThreshold", "format", err.Error()))
	}
	if q.Sign() < 0 {
		return httpx.Invalid(httpx.Field("reorderThreshold", "range", "must not be negative"))
	}
	_, err = tx.Exec(ctx, `INSERT INTO stock_thresholds (tenant_id, property_id, material_id, min_quantity) VALUES ($1, $2, $3, $4::numeric)
		ON CONFLICT (property_id, material_id) DO UPDATE SET min_quantity = excluded.min_quantity, updated_at = now()`,
		tenantID, propertyID, materialID, FormatQuantity(q))
	return err
}

func (m *Module) createMaterial(c *gin.Context) error {
	var in materialInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	sku := strings.ToUpper(strings.TrimSpace(in.SKU))
	places := 0
	if in.DecimalPlaces != nil {
		places = *in.DecimalPlaces
	}
	id := ids.New()
	var out MaterialItem
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var existing uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM materials WHERE sku = $1`, sku).Scan(&existing); err == nil {
			return httpx.Conflict(httpx.CodeDuplicate, "a material with that SKU already exists in this business").
				With("materialId", existing).
				With("fieldErrors", []httpx.FieldError{httpx.Field("sku", "taken", "is already in use")})
		} else if !db.IsNoRows(err) {
			return err
		}
		if err := checkSupplier(ctx, tx, in.SupplierID); err != nil {
			return err
		}
		catID, err := upsertCategory(ctx, tx, p.TenantID, in.CategoryName)
		if err != nil {
			return err
		}
		unitID, err := upsertUnit(ctx, tx, p.TenantID, in.BaseUnit)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO materials (tenant_id, id, sku, name, category_id, unit_id, decimal_places, default_supplier_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, p.TenantID, id, sku, strings.TrimSpace(in.Name), catID, unitID, places, in.SupplierID); err != nil {
			if db.IsUniqueViolation(err, "materials_tenant_id_sku_key") { // concurrent create
				return httpx.Conflict(httpx.CodeDuplicate, "a material with that SKU already exists in this business").
					With("fieldErrors", []httpx.FieldError{httpx.Field("sku", "taken", "is already in use")})
			}
			if db.IsCheckViolation(err, "") {
				return httpx.Invalid(httpx.Field("sku", "format", "must be letters, digits, '_' or '-' (max 32)"))
			}
			return err
		}
		if err := setThreshold(ctx, tx, p.TenantID, prop.ID, id, in.ReorderThreshold, places); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "material.created", TargetType: "material", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		out, err = scanMaterial(tx.QueryRow(ctx, materialSelect+` WHERE m.id = $2`, prop.ID, id))
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, out)
	return nil
}

type materialPatch struct {
	Name             *string     `json:"name" binding:"omitempty,min=1,max=120"`
	CategoryName     *string     `json:"categoryName" binding:"omitempty,max=80"`
	ReorderThreshold json.Number `json:"reorderThreshold"`
	SupplierID       *uuid.UUID  `json:"supplierId"`
	Active           *bool       `json:"active"`
}

// patchMaterial edits catalogue fields and this property's reorder threshold. The base unit and
// scale are fixed once created because stored quantities are expressed in them.
func (m *Module) patchMaterial(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "materialId", "material")
	if err != nil {
		return err
	}
	var in materialPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out MaterialItem
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var places int
		if err := tx.QueryRow(ctx, `SELECT decimal_places FROM materials WHERE id = $1 FOR UPDATE`, id).Scan(&places); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("material")
			}
			return err
		}
		if err := checkSupplier(ctx, tx, in.SupplierID); err != nil {
			return err
		}
		var catID *uuid.UUID
		if in.CategoryName != nil {
			if catID, err = upsertCategory(ctx, tx, p.TenantID, *in.CategoryName); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE materials SET name = coalesce($2, name),
			category_id = CASE WHEN $3::boolean THEN $4 ELSE category_id END,
			default_supplier_id = coalesce($5, default_supplier_id), is_active = coalesce($6, is_active) WHERE id = $1`,
			id, in.Name, in.CategoryName != nil, catID, in.SupplierID, in.Active); err != nil {
			return err
		}
		if err := setThreshold(ctx, tx, p.TenantID, prop.ID, id, in.ReorderThreshold, places); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "material.updated", TargetType: "material", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		out, err = scanMaterial(tx.QueryRow(ctx, materialSelect+` WHERE m.id = $2`, prop.ID, id))
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// ---- Suppliers (tenant-wide) ----

// Supplier is a material supplier.
type Supplier struct {
	SupplierID   uuid.UUID `json:"supplierId"`
	Name         string    `json:"name"`
	ContactEmail *string   `json:"contactEmail"`
	ContactPhone *string   `json:"contactPhone"`
	LeadTimeDays *int      `json:"leadTimeDays"`
}

const supplierSelect = `SELECT id, name, contact_email, contact_phone, lead_time_days FROM suppliers`

func (m *Module) listSuppliers(c *gin.Context) error {
	var items []Supplier
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, supplierSelect+` WHERE is_active ORDER BY name, id LIMIT 500`)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Supplier])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, 500, func(Supplier) any { return nil }))
	return nil
}

type supplierInput struct {
	Name         string  `json:"name" binding:"required,min=1,max=120"`
	ContactEmail *string `json:"contactEmail" binding:"omitempty,email,max=320"`
	ContactPhone *string `json:"contactPhone" binding:"omitempty,max=40"`
	LeadTimeDays *int    `json:"leadTimeDays" binding:"omitempty,min=0,max=365"`
}

func (m *Module) createSupplier(c *gin.Context) error {
	var in supplierInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	id := ids.New()
	var out Supplier
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO suppliers (tenant_id, id, name, contact_email, contact_phone, lead_time_days)
			VALUES ($1, $2, $3, $4, $5, $6)`, p.TenantID, id, strings.TrimSpace(in.Name), in.ContactEmail, in.ContactPhone, in.LeadTimeDays); err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a supplier with that name already exists")
			}
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "supplier.created", TargetType: "supplier", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, supplierSelect+` WHERE id = $1`, id)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Supplier])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, out)
	return nil
}

// ---- Storage locations and departments (property-scoped) ----

// StorageLocation is a stock location at a property.
type StorageLocation struct {
	LocationID uuid.UUID `json:"locationId"`
	PropertyID uuid.UUID `json:"propertyId"`
	Name       string    `json:"name"`
	Code       string    `json:"code"`
}

// Department is a consuming department at a property.
type Department struct {
	DepartmentID uuid.UUID `json:"departmentId"`
	PropertyID   uuid.UUID `json:"propertyId"`
	Name         string    `json:"name"`
	Code         string    `json:"code"`
}

type codeNameInput struct {
	Name string `json:"name" binding:"required,min=1,max=80"`
	Code string `json:"code" binding:"required,min=1,max=16"`
}

func listCodeNamed[T any](m *Module, c *gin.Context, table string) error {
	prop := auth.PropertyFrom(c)
	var items []T
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, property_id, name, code FROM `+table+` WHERE property_id = $1 ORDER BY name, id`, prop.ID)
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

func createCodeNamed[T any](m *Module, c *gin.Context, table, what string) error {
	var in codeNameInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	id := ids.New()
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	var out T
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO `+table+` (tenant_id, property_id, id, code, name) VALUES ($1, $2, $3, $4, $5)`,
			p.TenantID, prop.ID, id, code, strings.TrimSpace(in.Name)); err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a "+what+" with that code already exists").
					With("fieldErrors", []httpx.FieldError{httpx.Field("code", "taken", "is already in use")})
			}
			if db.IsCheckViolation(err, "") {
				return httpx.Invalid(httpx.Field("code", "format", "must be letters, digits, '_' or '-' (max 16)"))
			}
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: what + ".created", TargetType: what, TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, property_id, name, code FROM `+table+` WHERE id = $1`, id)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, out)
	return nil
}

func ratFromText(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return new(big.Rat)
	}
	return r
}
