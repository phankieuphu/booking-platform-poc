package access

import (
	"context"
	"net/http"
	"strconv"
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

// Platform administration runs on the hotel_platform database role, which has read-only RLS
// policies for the tenant directory and nothing else. Every platform request is audited.

func (m *Module) platformAudit(c *gin.Context, actor uuid.UUID, action, targetType, targetID string, meta map[string]any) error {
	return m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Event{ActorID: &actor, Action: action, TargetType: targetType, TargetID: targetID,
			RequestID: httpx.RequestID(c), Metadata: meta})
	})
}

// PlatformTenant is PlatformTenantSummary (slug is an extra).
type PlatformTenant struct {
	TenantID         uuid.UUID `json:"tenantId"`
	Name             string    `json:"name"`
	LegalName        string    `json:"legalName"`
	Slug             string    `json:"slug"`
	Status           string    `json:"status"`
	PropertyCount    int       `json:"propertyCount"`
	ActiveStaffCount int       `json:"activeStaffCount"`
	CreatedAt        time.Time `json:"createdAt"`
}

type nameCursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"id"`
}

const platformTenantSelect = `
	SELECT t.id, t.name, t.legal_name, t.slug, t.status,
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
	sort, err := httpx.QueryEnum(c, "sort", "name", "-createdAt")
	if err != nil {
		return err
	}
	var cur struct {
		Name string    `json:"n"`
		At   time.Time `json:"at"`
		ID   uuid.UUID `json:"id"`
	}
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	order, after := `t.name, t.id`, `(t.name, t.id) > ($4::text, $5::uuid)`
	var curKey any = cur.Name
	if sort == "-createdAt" {
		order, after, curKey = `t.created_at DESC, t.id DESC`, `(t.created_at, t.id) < ($4::timestamptz, $5::uuid)`, cur.At
	}
	q := strings.TrimSpace(c.Query("q"))
	var out httpx.List[PlatformTenant]
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, platformTenantSelect+`
			WHERE ($1 = '' OR t.name ILIKE '%' || $1 || '%' OR t.slug ILIKE '%' || $1 || '%' OR t.legal_name ILIKE '%' || $1 || '%')
			  AND ($2 = '' OR t.status = $2)
			  AND ($3::boolean = false OR `+after+`)
			ORDER BY `+order+` LIMIT $6`, q, status, has, curKey, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformTenant])
		if err != nil {
			return err
		}
		out = httpx.Paginate(items, page.Limit, func(t PlatformTenant) any {
			return map[string]any{"n": t.Name, "at": t.CreatedAt, "id": t.TenantID}
		})
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.tenants.listed", TargetType: "tenant",
			RequestID: httpx.RequestID(c), Metadata: map[string]any{"q": q, "status": status}})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// PlatformProperty is PlatformPropertySummary (status is an extra).
type PlatformProperty struct {
	PropertyID uuid.UUID `json:"propertyId"`
	TenantID   uuid.UUID `json:"tenantId"`
	TenantName string    `json:"tenantName"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Currency   string    `json:"currency"`
	TimeZone   string    `json:"timeZone"`
	RoomCount  int       `json:"roomCount"`
	Published  bool      `json:"published"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
}

const platformPropertySelect = `
	SELECT p.id, p.tenant_id, t.name, p.name, p.slug, p.currency, p.timezone,
	       (SELECT count(*) FROM rooms r WHERE r.property_id = p.id AND r.is_active)::int,
	       p.status = 'published', p.status, p.created_at
	FROM properties p JOIN tenants t ON t.id = p.tenant_id`

// PlatformTenantDetail adds settings and properties to the summary.
type PlatformTenantDetail struct {
	PlatformTenant
	SupportEmail         *string            `json:"supportEmail"`
	BrandingPrimaryColor *string            `json:"brandingPrimaryColor"`
	Properties           []PlatformProperty `json:"properties"`
}

func (m *Module) platformTenantDetail(c *gin.Context) error {
	p := auth.FromContext(c)
	id, err := httpx.PathUUID(c, "tenantId", "tenant")
	if err != nil {
		return err
	}
	var out PlatformTenantDetail
	err = m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, platformTenantSelect+` WHERE t.id = $1`, id)
		if err != nil {
			return err
		}
		out.PlatformTenant, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[PlatformTenant])
		if db.IsNoRows(err) {
			return httpx.NotFound("tenant")
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT settings->>'supportEmail', branding->>'brandPrimaryColor' FROM tenants WHERE id = $1`, id).
			Scan(&out.SupportEmail, &out.BrandingPrimaryColor); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, platformPropertySelect+` WHERE p.tenant_id = $1 ORDER BY p.name, p.id`, id)
		if err != nil {
			return err
		}
		if out.Properties, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformProperty]); err != nil {
			return err
		}
		if out.Properties == nil {
			out.Properties = []PlatformProperty{}
		}
		return audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.tenant.viewed", TargetType: "tenant",
			TargetID: id.String(), RequestID: httpx.RequestID(c)})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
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
	published, err := httpx.QueryEnum(c, "published", "true", "false")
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
			  AND ($3 = '' OR (p.status = 'published') = ($3 = 'true'))
			  AND ($4::boolean = false OR (p.name, p.id) > ($5, $6))
			ORDER BY p.name, p.id LIMIT $7`, tenantID, q, published, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlatformProperty])
		if err != nil {
			return err
		}
		out = httpx.Paginate(items, page.Limit, func(x PlatformProperty) any { return nameCursor{x.Name, x.PropertyID} })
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

// PlatformSettings is the platform-wide configuration.
type PlatformSettings struct {
	DefaultHoldMinutes          int        `json:"defaultHoldMinutes"`
	LookupRateLimitPerMinute    int        `json:"lookupRateLimitPerMinute"`
	AllowNewTenantRegistrations bool       `json:"allowNewTenantRegistrations"`
	MaintenanceBanner           *string    `json:"maintenanceBanner"`
	UpdatedAt                   *time.Time `json:"updatedAt"`
}

// ReadPlatformSettings reads settings with defaults. It works on either runtime role.
func ReadPlatformSettings(ctx context.Context, tx pgx.Tx, lookupDefault int) (PlatformSettings, error) {
	s := PlatformSettings{DefaultHoldMinutes: 10, LookupRateLimitPerMinute: lookupDefault, AllowNewTenantRegistrations: true}
	err := tx.QueryRow(ctx, `
		SELECT coalesce((SELECT (value #>> '{}')::int FROM platform_settings WHERE key = 'default_hold_minutes'), $1),
		       coalesce((SELECT (value #>> '{}')::int FROM platform_settings WHERE key = 'lookup_rate_limit_per_minute'), $2),
		       coalesce((SELECT (value #>> '{}')::boolean FROM platform_settings WHERE key = 'allow_new_tenant_registrations'), true),
		       (SELECT value #>> '{}' FROM platform_settings WHERE key = 'maintenance_banner'),
		       (SELECT max(updated_at) FROM platform_settings)`, s.DefaultHoldMinutes, s.LookupRateLimitPerMinute).
		Scan(&s.DefaultHoldMinutes, &s.LookupRateLimitPerMinute, &s.AllowNewTenantRegistrations, &s.MaintenanceBanner, &s.UpdatedAt)
	return s, err
}

func (m *Module) platformSettings(ctx context.Context) (PlatformSettings, error) {
	var s PlatformSettings
	err := m.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		s, err = ReadPlatformSettings(ctx, tx, m.Cfg.LookupRateLimit)
		return err
	})
	return s, err
}

func (m *Module) getPlatformSettings(c *gin.Context) error {
	var out PlatformSettings
	err := m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = ReadPlatformSettings(ctx, tx, m.Cfg.LookupRateLimit)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

type platformSettingsInput struct {
	DefaultHoldMinutes          *int    `json:"defaultHoldMinutes" binding:"omitempty,min=1,max=60"`
	LookupRateLimitPerMinute    *int    `json:"lookupRateLimitPerMinute" binding:"omitempty,min=1,max=1000"`
	AllowNewTenantRegistrations *bool   `json:"allowNewTenantRegistrations"`
	MaintenanceBanner           *string `json:"maintenanceBanner" binding:"omitempty,max=500"`
	UpdatedAt                   *string `json:"updatedAt"` // read-only; ignored
}

func (m *Module) patchPlatformSettings(c *gin.Context) error {
	var in platformSettingsInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	changes := map[string]any{}
	if in.DefaultHoldMinutes != nil {
		changes["default_hold_minutes"] = *in.DefaultHoldMinutes
	}
	if in.LookupRateLimitPerMinute != nil {
		changes["lookup_rate_limit_per_minute"] = *in.LookupRateLimitPerMinute
	}
	if in.AllowNewTenantRegistrations != nil {
		changes["allow_new_tenant_registrations"] = *in.AllowNewTenantRegistrations
	}
	if in.MaintenanceBanner != nil {
		changes["maintenance_banner"] = *in.MaintenanceBanner
	}
	var out PlatformSettings
	err := m.DB.InPlatform(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		for k, v := range changes {
			if _, err := tx.Exec(ctx, `INSERT INTO platform_settings (key, value, updated_at, updated_by) VALUES ($1, to_jsonb($2::text)::jsonb, now(), $3)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now(), updated_by = excluded.updated_by`,
				k, jsonScalar(v), p.IdentityID); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{ActorID: &p.IdentityID, Action: "platform.settings.updated",
			TargetType: "platform_settings", RequestID: httpx.RequestID(c), Metadata: changes}); err != nil {
			return err
		}
		var err error
		out, err = ReadPlatformSettings(ctx, tx, m.Cfg.LookupRateLimit)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// jsonScalar renders a setting as text; settings are read back with value #>> '{}' and cast.
func jsonScalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	}
	return ""
}
