// Package property manages properties and their physical layout (buildings, floors, rooms), room
// types, rate plans, seasonal rules, the room calendar, and operational room status.
package property

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Module wires property endpoints.
type Module struct{ app.Deps }

// Property is PropertyDetail; fields after "published" are backend extras.
type Property struct {
	PropertyID          uuid.UUID `json:"propertyId"`
	TenantID            uuid.UUID `json:"tenantId"`
	Name                string    `json:"name"`
	Slug                string    `json:"slug"`
	Description         string    `json:"description"`
	Address             string    `json:"address"`
	Currency            string    `json:"currency"`
	TimeZone            string    `json:"timeZone"`
	ArrivalCutoffTime   string    `json:"arrivalCutoffTime"`
	NoShowCutoffTime    string    `json:"noShowCutoffTime"`
	HoldDurationMinutes int       `json:"holdDurationMinutes"`
	Published           bool      `json:"published"`
	Status              string    `json:"status"`
	CheckInTime         string    `json:"checkInTime"`
	CheckOutTime        string    `json:"checkOutTime"`
	TaxRateBps          int       `json:"taxRateBps"`
	ContactEmail        *string   `json:"contactEmail"`
	ContactPhone        *string   `json:"contactPhone"`
	Amenities           []string  `json:"amenities"`
	CreatedAt           time.Time `json:"createdAt"`
}

const propertySelect = `
	SELECT id, tenant_id, name, slug, description, address, currency, timezone, to_char(arrival_cutoff_time, 'HH24:MI'),
	       to_char(no_show_cutoff_time, 'HH24:MI'), hold_minutes, status = 'published', status,
	       to_char(check_in_time, 'HH24:MI'), to_char(check_out_time, 'HH24:MI'), tax_rate_bps, contact_email, contact_phone,
	       amenities, created_at
	FROM properties`

func getProperty(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Property, error) {
	rows, err := tx.Query(ctx, propertySelect+` WHERE id = $1`, id)
	if err != nil {
		return Property{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Property])
	if db.IsNoRows(err) {
		return p, httpx.NotFound("property")
	}
	return p, err
}

func (m *Module) listProperties(c *gin.Context) error {
	p := auth.FromContext(c)
	status, err := httpx.QueryEnum(c, "status", "draft", "published", "archived")
	if err != nil {
		return err
	}
	items := []Property{}
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, propertySelect+` WHERE ($1 = '' AND status <> 'archived' OR status = $1) ORDER BY name, id`, status)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Property])
		for _, pr := range all {
			if p.CanAccessProperty(pr.PropertyID) {
				items = append(items, pr)
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.List[Property]{Items: items})
	return nil
}

type propertyInput struct {
	Name                string   `json:"name" binding:"required,min=1,max=200"`
	Slug                string   `json:"slug" binding:"required,slug"`
	Currency            string   `json:"currency" binding:"required,currency"`
	TimeZone            string   `json:"timeZone" binding:"required,timezone"`
	Description         string   `json:"description" binding:"max=5000"`
	Address             string   `json:"address" binding:"max=1000"`
	ArrivalCutoffTime   *string  `json:"arrivalCutoffTime" binding:"omitempty,clock"`
	NoShowCutoffTime    *string  `json:"noShowCutoffTime" binding:"omitempty,clock"`
	HoldDurationMinutes *int     `json:"holdDurationMinutes" binding:"omitempty,min=1,max=60"`
	Published           *bool    `json:"published"`
	CheckInTime         *string  `json:"checkInTime" binding:"omitempty,clock"`
	CheckOutTime        *string  `json:"checkOutTime" binding:"omitempty,clock"`
	TaxRateBps          *int     `json:"taxRateBps" binding:"omitempty,min=0,max=10000"`
	ContactEmail        *string  `json:"contactEmail" binding:"omitempty,email"`
	ContactPhone        *string  `json:"contactPhone" binding:"omitempty,max=40"`
	Amenities           []string `json:"amenities" binding:"max=50,dive,min=1,max=60"`
}

func statusFor(published *bool) *string {
	if published == nil {
		return nil
	}
	s := "draft"
	if *published {
		s = "published"
	}
	return &s
}

func (m *Module) createProperty(c *gin.Context) error {
	var in propertyInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	if in.Amenities == nil {
		in.Amenities = []string{}
	}
	id := ids.New()
	var out Property
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO properties (tenant_id, id, name, slug, timezone, currency, description, address, contact_email,
			  contact_phone, amenities, arrival_cutoff_time, no_show_cutoff_time, hold_minutes, status, check_in_time, check_out_time, tax_rate_bps)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, coalesce($12::time, '22:00'), coalesce($13::time, '23:00'),
			  coalesce($14, (SELECT (settings->>'defaultHoldMinutes')::int FROM tenants WHERE id = $1), 10), coalesce($15, 'draft'),
			  coalesce($16::time, '15:00'), coalesce($17::time, '11:00'), coalesce($18, 0))`,
			p.TenantID, id, in.Name, in.Slug, in.TimeZone, in.Currency, in.Description, in.Address, in.ContactEmail,
			in.ContactPhone, in.Amenities, in.ArrivalCutoffTime, in.NoShowCutoffTime, in.HoldDurationMinutes, statusFor(in.Published),
			in.CheckInTime, in.CheckOutTime, in.TaxRateBps)
		if err != nil {
			if db.IsUniqueViolation(err, "properties_slug_key") {
				return httpx.Conflict("SLUG_TAKEN", "that property slug is already in use").
					With("fieldErrors", []httpx.FieldError{httpx.Field("slug", "taken", "is already in use")})
			}
			return err
		}
		// A creator without tenant-wide access is assigned to the property so they can manage it.
		if !p.AllProperties() {
			if _, err := tx.Exec(ctx, `INSERT INTO property_assignments (tenant_id, membership_id, property_id) VALUES ($1, $2, $3)`,
				p.TenantID, p.MembershipID, id); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &id, ActorID: &p.IdentityID,
			Action: "property.created", TargetType: "property", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		out, err = getProperty(ctx, tx, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, out)
	return nil
}

func (m *Module) getPropertyH(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out Property
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = getProperty(ctx, tx, prop.ID)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

type propertyPatch struct {
	Name                *string   `json:"name" binding:"omitempty,min=1,max=200"`
	Description         *string   `json:"description" binding:"omitempty,max=5000"`
	Address             *string   `json:"address" binding:"omitempty,max=1000"`
	TimeZone            *string   `json:"timeZone" binding:"omitempty,timezone"`
	Currency            *string   `json:"currency" binding:"omitempty,currency"`
	ArrivalCutoffTime   *string   `json:"arrivalCutoffTime" binding:"omitempty,clock"`
	NoShowCutoffTime    *string   `json:"noShowCutoffTime" binding:"omitempty,clock"`
	HoldDurationMinutes *int      `json:"holdDurationMinutes" binding:"omitempty,min=1,max=60"`
	Published           *bool     `json:"published"`
	Status              *string   `json:"status" binding:"omitempty,oneof=draft published archived"`
	CheckInTime         *string   `json:"checkInTime" binding:"omitempty,clock"`
	CheckOutTime        *string   `json:"checkOutTime" binding:"omitempty,clock"`
	TaxRateBps          *int      `json:"taxRateBps" binding:"omitempty,min=0,max=10000"`
	ContactEmail        *string   `json:"contactEmail" binding:"omitempty,email"`
	ContactPhone        *string   `json:"contactPhone" binding:"omitempty,max=40"`
	Amenities           *[]string `json:"amenities" binding:"omitempty,max=50,dive,min=1,max=60"`
	// Read-only fields a client may echo back from PropertyDetail; ignored.
	PropertyID *string `json:"propertyId"`
	TenantID   *string `json:"tenantId"`
	Slug       *string `json:"slug"`
	CreatedAt  *string `json:"createdAt"`
}

// patchProperty updates property settings. Currency is fixed after creation because confirmed
// prices and financial history are recorded in it.
func (m *Module) patchProperty(c *gin.Context) error {
	var in propertyPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	if in.Currency != nil && *in.Currency != prop.Currency {
		return httpx.Invalid(httpx.Field("currency", "immutable", "currency cannot change after creation"))
	}
	status := in.Status
	if status == nil {
		status = statusFor(in.Published)
	}
	var out Property
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE properties SET
			  name = coalesce($2, name), status = coalesce($3, status), timezone = coalesce($4, timezone),
			  description = coalesce($5, description), address = coalesce($6, address),
			  contact_email = coalesce($7, contact_email), contact_phone = coalesce($8, contact_phone),
			  amenities = coalesce($9, amenities), check_in_time = coalesce($10::time, check_in_time),
			  check_out_time = coalesce($11::time, check_out_time), no_show_cutoff_time = coalesce($12::time, no_show_cutoff_time),
			  hold_minutes = coalesce($13, hold_minutes), tax_rate_bps = coalesce($14, tax_rate_bps),
			  arrival_cutoff_time = coalesce($15::time, arrival_cutoff_time), updated_at = now()
			WHERE id = $1`, prop.ID, in.Name, status, in.TimeZone, in.Description, in.Address, in.ContactEmail,
			in.ContactPhone, in.Amenities, in.CheckInTime, in.CheckOutTime, in.NoShowCutoffTime, in.HoldDurationMinutes, in.TaxRateBps,
			in.ArrivalCutoffTime)
		if err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "property.updated", TargetType: "property", TargetID: prop.ID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"status": status}}); err != nil {
			return err
		}
		out, err = getProperty(ctx, tx, prop.ID)
		return err
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.JSON(http.StatusOK, out)
	return nil
}

// inTx runs fn in the caller's tenant transaction.
func (m *Module) inTx(c *gin.Context, fn db.TxFunc) error {
	return m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), fn)
}

// deleteRow deletes a property-owned row; rows still referenced by others yield 409.
func (m *Module) deleteRow(c *gin.Context, table, param, what string) error {
	id, err := httpx.PathUUID(c, param, what)
	if err != nil {
		return err
	}
	prop := auth.PropertyFrom(c)
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE id = $1 AND property_id = $2`, id, prop.ID)
		if err != nil {
			if code, _ := db.PgCode(err); code == "23503" {
				return httpx.Conflict("IN_USE", what+" is still referenced and cannot be deleted")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound(what)
		}
		p := auth.FromContext(c)
		return audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: what + ".deleted", TargetType: what, TargetID: id.String(), RequestID: httpx.RequestID(c)})
	})
	if err != nil {
		return err
	}
	m.Cache.Bump(c.Request.Context(), "avail:"+prop.ID.String())
	c.Status(http.StatusNoContent)
	return nil
}
