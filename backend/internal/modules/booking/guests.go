package booking

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Guest profiles are tenant-owned, but staff only see guests connected to the property they are
// working in: created there or linked to one of its reservations.
const guestVisible = `(g.created_property_id = $1 OR EXISTS (
	SELECT 1 FROM reservation_guests rg WHERE rg.guest_id = g.id AND rg.property_id = $1))`

// Guest is the staff guest profile.
type Guest struct {
	ID             uuid.UUID         `json:"id"`
	FirstName      string            `json:"firstName"`
	LastName       string            `json:"lastName"`
	Email          *string           `json:"email"`
	Phone          *string           `json:"phone"`
	Nationality    *string           `json:"nationality"`
	DocumentNumber *string           `json:"documentNumber"`
	Notes          string            `json:"notes"`
	Preferences    map[string]string `json:"preferences"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

const guestCols = `g.id, g.first_name, g.last_name, g.email, g.phone, g.nationality, g.document_number, g.notes,
	coalesce((SELECT jsonb_object_agg(p.key, p.value) FROM guest_preferences p WHERE p.guest_id = g.id), '{}'::jsonb),
	g.created_at, g.updated_at`

type guestCursor struct {
	Last string    `json:"l"`
	ID   uuid.UUID `json:"id"`
}

func (m *Module) listGuests(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	var cur guestCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var items []Guest
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+guestCols+` FROM guests g WHERE `+guestVisible+`
			AND ($2 = '' OR g.last_name ILIKE $2 || '%' OR g.first_name ILIKE $2 || '%' OR g.email_normalized LIKE lower($2) || '%' OR g.phone = $2)
			AND ($3::boolean = false OR (lower(g.last_name), g.id) > ($4, $5))
			ORDER BY lower(g.last_name), g.id LIMIT $6`, prop.ID, q, has, cur.Last, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Guest])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(g Guest) any { return guestCursor{strings.ToLower(g.LastName), g.ID} }))
	return nil
}

type guestCreate struct {
	GuestInput
	DocumentNumber *string `json:"documentNumber" binding:"omitempty,max=60"`
	Notes          string  `json:"notes" binding:"max=2000"`
}

func (m *Module) createGuest(c *gin.Context) error {
	var in guestCreate
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var g Guest
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		id, err := upsertGuest(ctx, tx, p.TenantID, prop.ID, in.GuestInput)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE guests SET document_number = coalesce($2, document_number), notes = $3 WHERE id = $1`, id, in.DocumentNumber, in.Notes); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "guest.created",
			TargetType: "guest", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		g, err = loadGuest(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, g)
	return nil
}

func loadGuest(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (Guest, error) {
	rows, err := tx.Query(ctx, `SELECT `+guestCols+` FROM guests g WHERE g.id = $2 AND `+guestVisible, propertyID, id)
	if err != nil {
		return Guest{}, err
	}
	g, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Guest])
	if db.IsNoRows(err) {
		return g, httpx.NotFound("guest")
	}
	return g, err
}

func (m *Module) getGuest(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "guestId", "guest")
	if err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out gin.H
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		g, err := loadGuest(ctx, tx, prop.ID, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.booking_reference, r.source, r.status, r.payment_status, to_char(r.arrival, 'YYYY-MM-DD'),
			       to_char(r.departure, 'YYYY-MM-DD'), g.id, g.first_name || ' ' || g.last_name, g.email,
			       (SELECT count(*) FROM reservation_lines l WHERE l.reservation_id = r.id AND l.status = 'active')::int,
			       coalesce((SELECT array_agg(DISTINCT rm.number) FROM room_allocations a JOIN rooms rm ON rm.id = a.room_id
			                 WHERE a.reservation_id = r.id AND a.status IN ('confirmed', 'in_house')), '{}'),
			       jsonb_build_object('amountMinor', r.grand_total_minor, 'currency', r.currency), r.created_at
			FROM reservations r JOIN guests g ON g.id = r.primary_guest_id
			WHERE r.property_id = $1 AND EXISTS (SELECT 1 FROM reservation_guests rg WHERE rg.reservation_id = r.id AND rg.guest_id = $2)
			ORDER BY r.arrival DESC LIMIT 100`, prop.ID, id)
		if err != nil {
			return err
		}
		history, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ReservationSummary])
		if err != nil {
			return err
		}
		if history == nil {
			history = []ReservationSummary{}
		}
		out = gin.H{"guest": g, "reservations": history}
		return nil
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

type guestPatch struct {
	FirstName      *string `json:"firstName" binding:"omitempty,min=1,max=100"`
	LastName       *string `json:"lastName" binding:"omitempty,min=1,max=100"`
	Email          *string `json:"email" binding:"omitempty,email,max=320"`
	Phone          *string `json:"phone" binding:"omitempty,max=40"`
	Nationality    *string `json:"nationality" binding:"omitempty,len=2,uppercase"`
	DocumentNumber *string `json:"documentNumber" binding:"omitempty,max=60"`
	Notes          *string `json:"notes" binding:"omitempty,max=2000"`
}

func (m *Module) patchGuest(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "guestId", "guest")
	if err != nil {
		return err
	}
	var in guestPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var g Guest
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := loadGuest(ctx, tx, prop.ID, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE guests SET first_name = coalesce($2, first_name), last_name = coalesce($3, last_name),
			email = coalesce($4, email), email_normalized = coalesce(lower($4), email_normalized), phone = coalesce($5, phone),
			nationality = coalesce($6, nationality), document_number = coalesce($7, document_number), notes = coalesce($8, notes),
			updated_at = now() WHERE id = $1`, id, in.FirstName, in.LastName, in.Email, in.Phone, in.Nationality, in.DocumentNumber, in.Notes); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "guest.updated",
			TargetType: "guest", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		g, err = loadGuest(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, g)
	return nil
}

type preferencesInput struct {
	Preferences map[string]string `json:"preferences" binding:"max=40,dive,keys,min=1,max=40,endkeys,max=500"`
}

func (m *Module) putPreferences(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "guestId", "guest")
	if err != nil {
		return err
	}
	var in preferencesInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var g Guest
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := loadGuest(ctx, tx, prop.ID, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM guest_preferences WHERE guest_id = $1`, id); err != nil {
			return err
		}
		for k, v := range in.Preferences {
			if _, err := tx.Exec(ctx, `INSERT INTO guest_preferences (tenant_id, guest_id, key, value) VALUES ($1, $2, $3, $4)`, p.TenantID, id, k, v); err != nil {
				if db.IsCheckViolation(err, "") {
					return httpx.Invalid(httpx.Field("preferences."+k, "format", "keys must be lowercase snake_case"))
				}
				return err
			}
		}
		g, err = loadGuest(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, g)
	return nil
}
