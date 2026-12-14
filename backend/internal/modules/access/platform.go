package access

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Platform administration runs on the hotel_platform database role, which has read-only RLS
// policies for the tenant directory and nothing else. Every platform request is audited.

type platformLoginInput struct {
	Email            string `json:"email" binding:"required,email,max=320"`
	Password         string `json:"password" binding:"required,max=200"`
	IssueBearerToken bool   `json:"issueBearerToken"`
}

func (m *Module) createPlatformSession(c *gin.Context) error {
	var in platformLoginInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if err := m.loginLimited(c, in.Email); err != nil {
		return err
	}
	ident, err := m.checkCredentials(c.Request.Context(), in.Email, in.Password)
	if err != nil {
		return err
	}
	if !ident.Platform {
		return httpx.NewError(http.StatusUnauthorized, "INVALID_CREDENTIALS", "email or password is incorrect")
	}
	token, csrf, expires, err := m.insertSession(c.Request.Context(), ident.ID, nil, auth.KindPlatform)
	if err != nil {
		return err
	}
	if err := m.platformAudit(c, ident.ID, "platform.session.created", "identity", ident.ID.String(), nil); err != nil {
		return err
	}
	m.Auth.SetSessionCookies(c, token, csrf, m.Cfg.SessionTTL)
	resp := SessionResponse{ExpiresAt: expires, CSRFToken: csrf}
	if in.IssueBearerToken {
		resp.Token = &token
	}
	c.JSON(http.StatusCreated, resp)
	return nil
}

func (m *Module) platformAudit(c *gin.Context, actor uuid.UUID, action, targetType, targetID string, meta map[string]any) error {
	return m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Event{ActorID: &actor, Action: action, TargetType: targetType, TargetID: targetID,
			RequestID: httpx.RequestID(c), Metadata: meta})
	})
}

func (m *Module) platformMe(c *gin.Context) error {
	p := auth.FromContext(c)
	c.JSON(http.StatusOK, gin.H{"identity": IdentityView{ID: p.IdentityID, Email: p.Email, FullName: p.FullName},
		"isPlatformAdmin": true, "csrfToken": p.CSRFToken})
	return nil
}

// PlatformTenant is a tenant directory row.
type PlatformTenant struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Status        string    `json:"status"`
	PropertyCount int       `json:"propertyCount"`
	StaffCount    int       `json:"staffCount"`
	CreatedAt     time.Time `json:"createdAt"`
}

type nameCursor struct {
	Name string    `json:"name"`
	ID   uuid.UUID `json:"id"`
}

const platformTenantSelect = `
	SELECT t.id, t.name, t.slug, t.status,
	       (SELECT count(*) FROM properties p WHERE p.tenant_id = t.id)::int,
	       (SELECT count(*) FROM memberships ms WHERE ms.tenant_id = t.id AND ms.status = 'active')::int,
	       t.created_at
	FROM tenants t`

func (m *Module) platformTenants(c *gin.Context) error {
	p := auth.FromContext(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	status, err := httpx.QueryEnum(c, "status", "active", "suspended")
	if err != nil {
		return err
	}
	var cur nameCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var out httpx.List[PlatformTenant]
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, platformTenantSelect+`
			WHERE ($1 = '' OR t.name ILIKE '%' || $1 || '%' OR t.slug ILIKE '%' || $1 || '%')
			  AND ($2 = '' OR t.status = $2)
			  AND ($3::boolean = false OR (t.name, t.id) > ($4, $5))
			ORDER BY t.name, t.id LIMIT $6`, q, status, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformTenant])
		if err != nil {
			return err
		}
		out = httpx.Paginate(items, page.Limit, func(t PlatformTenant) any { return nameCursor{t.Name, t.ID} })
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.tenants.listed", TargetType: "tenant",
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"q": q, "status": status}})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// PlatformProperty is a property directory row.
type PlatformProperty struct {
	ID         uuid.UUID `json:"id"`
	TenantID   uuid.UUID `json:"tenantId"`
	TenantName string    `json:"tenantName"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Status     string    `json:"status"`
	Timezone   string    `json:"timezone"`
	Currency   string    `json:"currency"`
	RoomCount  int       `json:"roomCount"`
	CreatedAt  time.Time `json:"createdAt"`
}

const platformPropertySelect = `
	SELECT p.id, p.tenant_id, t.name, p.name, p.slug, p.status, p.timezone, p.currency,
	       (SELECT count(*) FROM rooms r WHERE r.property_id = p.id AND r.is_active)::int, p.created_at
	FROM properties p JOIN tenants t ON t.id = p.tenant_id`

func (m *Module) platformTenantDetail(c *gin.Context) error {
	p := auth.FromContext(c)
	id, err := httpx.PathUUID(c, "tenantId", "tenant")
	if err != nil {
		return err
	}
	var t PlatformTenant
	var props []PlatformProperty
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx, platformTenantSelect+` WHERE t.id = $1`, id)
		if err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Status, &t.PropertyCount, &t.StaffCount, &t.CreatedAt); err != nil {
			if err == pgx.ErrNoRows {
				return httpx.NotFound("tenant")
			}
			return err
		}
		rows, err := tx.Query(ctx, platformPropertySelect+` WHERE p.tenant_id = $1 ORDER BY p.name, p.id`, id)
		if err != nil {
			return err
		}
		if props, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformProperty]); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.tenant.viewed", TargetType: "tenant",
			TargetID: id.String(), RequestID: httpx.RequestID(c)})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, gin.H{"tenant": t, "properties": props})
	return nil
}

func (m *Module) platformProperties(c *gin.Context) error {
	p := auth.FromContext(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	tenantID, err := httpx.QueryUUID(c, "tenantId")
	if err != nil {
		return err
	}
	var cur nameCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var out httpx.List[PlatformProperty]
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, platformPropertySelect+`
			WHERE ($1::uuid IS NULL OR p.tenant_id = $1)
			  AND ($2 = '' OR p.name ILIKE '%' || $2 || '%' OR p.slug ILIKE '%' || $2 || '%')
			  AND ($3::boolean = false OR (p.name, p.id) > ($4, $5))
			ORDER BY p.name, p.id LIMIT $6`, tenantID, q, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformProperty])
		if err != nil {
			return err
		}
		out = httpx.Paginate(items, page.Limit, func(x PlatformProperty) any { return nameCursor{x.Name, x.ID} })
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.properties.listed", TargetType: "property",
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"tenantId": tenantID, "q": q}})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

func (m *Module) platformAuditEvents(c *gin.Context) error {
	p := auth.FromContext(c)
	tenantID, err := httpx.QueryUUID(c, "tenantId")
	if err != nil {
		return err
	}
	var out httpx.List[AuditEvent]
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		if out, err = queryAudit(ctx, tx, c, tenantID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.audit.listed", TargetType: "audit_event",
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"tenantId": tenantID}})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// Platform settings are a fixed, validated set of keys.
type platformSettingsInput struct {
	RegistrationOpen   *bool   `json:"registrationOpen"`
	MaintenanceMessage *string `json:"maintenanceMessage" binding:"omitempty,max=500"`
	SupportEmail       *string `json:"supportEmail" binding:"omitempty,email"`
	DefaultHoldMinutes *int    `json:"defaultHoldMinutes" binding:"omitempty,min=1,max=60"`
}

var settingKeys = map[string]string{
	"registrationOpen":   "registration_open",
	"maintenanceMessage": "maintenance_message",
	"supportEmail":       "support_email",
	"defaultHoldMinutes": "default_hold_minutes",
}

func (m *Module) readPlatformSettings(ctx context.Context, tx pgx.Tx) (map[string]any, error) {
	out := map[string]any{"registrationOpen": true, "maintenanceMessage": "", "supportEmail": "", "defaultHoldMinutes": 10}
	rows, err := tx.Query(ctx, `SELECT key, value FROM platform_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rev := map[string]string{}
	for k, v := range settingKeys {
		rev[v] = k
	}
	for rows.Next() {
		var key string
		var val any
		if err := rows.Scan(&key, &val); err != nil {
			return nil, err
		}
		if k, ok := rev[key]; ok {
			out[k] = val
		}
	}
	return out, rows.Err()
}

func (m *Module) getPlatformSettings(c *gin.Context) error {
	var out map[string]any
	err := m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = m.readPlatformSettings(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

func (m *Module) patchPlatformSettings(c *gin.Context) error {
	var in platformSettingsInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	raw, _ := json.Marshal(in)
	var changes map[string]any
	_ = json.Unmarshal(raw, &changes)
	var out map[string]any
	err := m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		for k, v := range changes {
			if v == nil {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO platform_settings (key, value, updated_at, updated_by) VALUES ($1, $2, now(), $3)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now(), updated_by = excluded.updated_by`,
				settingKeys[k], v, p.IdentityID); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.settings.updated",
			TargetType: "platform_settings", RequestID: httpx.RequestID(c), Metadata: changes}); err != nil {
			return err
		}
		var err error
		out, err = m.readPlatformSettings(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
