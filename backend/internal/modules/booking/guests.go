package booking

import (
	"context"
	"net/http"
	"strings"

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
	var items []GuestSummary
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+guestCols+` FROM guests g WHERE `+guestVisible+`
			AND ($2 = '' OR g.last_name ILIKE $2 || '%' OR g.first_name ILIKE $2 || '%' OR g.email_normalized LIKE lower($2) || '%'
			     OR g.phone = $2 OR (g.first_name || ' ' || g.last_name) ILIKE '%' || $2 || '%')
			AND ($3::boolean = false OR (lower(g.last_name), g.id) > ($4, $5))
			ORDER BY lower(g.last_name), g.id LIMIT $6`, prop.ID, q, has, cur.Last, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[GuestSummary])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(g GuestSummary) any { return guestCursor{strings.ToLower(g.LastName), g.GuestID} }))
	return nil
}

type guestCreate struct {
	FirstName      string  `json:"firstName" binding:"required,min=1,max=100"`
	LastName       string  `json:"lastName" binding:"required,min=1,max=100"`
	Email          string  `json:"email" binding:"required,email,max=320"`
	Phone          *string `json:"phone" binding:"omitempty,max=40"`
	Preferences    *string `json:"preferences" binding:"omitempty,max=500"`
	Nationality    *string `json:"nationality" binding:"omitempty,len=2,uppercase"`
	DocumentNumber *string `json:"documentNumber" binding:"omitempty,max=60"`
	Notes          string  `json:"notes" binding:"max=2000"`
}

func setPreferences(ctx context.Context, tx pgx.Tx, tenantID, guestID uuid.UUID, pref *string) error {
	if pref == nil {
		return nil
	}
	if strings.TrimSpace(*pref) == "" {
		_, err := tx.Exec(ctx, `DELETE FROM guest_preferences WHERE guest_id = $1 AND key = 'general'`, guestID)
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO guest_preferences (tenant_id, guest_id, key, value) VALUES ($1, $2, 'general', $3)
		ON CONFLICT (guest_id, key) DO UPDATE SET value = excluded.value`, tenantID, guestID, *pref)
	return err
}

func (m *Module) createGuest(c *gin.Context) error {
	var in guestCreate
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var g GuestSummary
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		email := in.Email
		id, err := upsertGuest(ctx, tx, p.TenantID, prop.ID, GuestInput{FirstName: in.FirstName, LastName: in.LastName, Email: &email,
			Phone: in.Phone, Nationality: in.Nationality}, matchVisible)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE guests SET document_number = coalesce($2, document_number), notes = $3 WHERE id = $1`, id, in.DocumentNumber, in.Notes); err != nil {
			return err
		}
		if err := setPreferences(ctx, tx, p.TenantID, id, in.Preferences); err != nil {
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

func loadGuest(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (GuestSummary, error) {
	rows, err := tx.Query(ctx, `SELECT `+guestCols+` FROM guests g WHERE g.id = $2 AND `+guestVisible, propertyID, id)
	if err != nil {
		return GuestSummary{}, err
	}
	g, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[GuestSummary])
	if db.IsNoRows(err) {
		return g, httpx.NotFound("guest")
	}
	return g, err
}

// GuestDetail is a guest with its reservation history at this property (backend extra).
type GuestDetail struct {
	GuestSummary
	Reservations []ReservationSummary `json:"reservations"`
}

func (m *Module) getGuest(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "guestId", "guest")
	if err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var out GuestDetail
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if out.GuestSummary, err = loadGuest(ctx, tx, prop.ID, id); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+summaryCols+` FROM reservations r JOIN guests g ON g.id = r.primary_guest_id
			WHERE r.property_id = $1 AND EXISTS (SELECT 1 FROM reservation_guests rg WHERE rg.reservation_id = r.id AND rg.guest_id = $2)
			ORDER BY r.arrival DESC LIMIT 100`, prop.ID, id)
		if err != nil {
			return err
		}
		out.Reservations, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReservationSummary])
		if out.Reservations == nil {
			out.Reservations = []ReservationSummary{}
		}
		return err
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
	Preferences    *string `json:"preferences" binding:"omitempty,max=500"`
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
	var g GuestSummary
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
		if err := setPreferences(ctx, tx, p.TenantID, id, in.Preferences); err != nil {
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
