package access

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

type loginInput struct {
	Email            string     `json:"email" binding:"required,email,max=320"`
	Password         string     `json:"password" binding:"required,max=200"`
	TenantID         *uuid.UUID `json:"tenantId"`
	IssueBearerToken bool       `json:"issueBearerToken"`
}

// SessionResponse is returned when a session is created.
type SessionResponse struct {
	ExpiresAt time.Time `json:"expiresAt"`
	CSRFToken string    `json:"csrfToken"`
	Token     *string   `json:"token,omitempty"`
	Me        *Me       `json:"me,omitempty"`
}

type identityRow struct {
	ID       uuid.UUID
	Hash     string
	Platform bool
	Status   string
}

func (m *Module) checkCredentials(ctx context.Context, email, password string) (*identityRow, error) {
	var r identityRow
	err := m.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, password_hash, is_platform_admin, status FROM identities WHERE email_normalized = $1`,
			normalizeEmail(email)).Scan(&r.ID, &r.Hash, &r.Platform, &r.Status)
	})
	if err != nil && !db.IsNoRows(err) {
		return nil, err
	}
	if !auth.CheckPassword(r.Hash, password) || r.Status != "active" {
		return nil, httpx.NewError(http.StatusUnauthorized, "invalid_credentials", "email or password is incorrect")
	}
	return &r, nil
}

func (m *Module) loginLimited(c *gin.Context, email string) error {
	if !m.Cache.Allow(c.Request.Context(), "login:"+c.ClientIP()+":"+normalizeEmail(email), m.Cfg.LoginRateLimit, 15*time.Minute) {
		return httpx.NewError(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many sign-in attempts, try again later")
	}
	return nil
}

func (m *Module) createSession(c *gin.Context) error {
	var in loginInput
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
	ctx := c.Request.Context()
	tenants, err := m.identityTenants(ctx, ident.ID)
	if err != nil {
		return err
	}
	if len(tenants) == 0 {
		return httpx.NewError(http.StatusForbidden, "no_active_membership", "this account has no active business membership")
	}
	tenantID := tenants[0].ID
	if in.TenantID != nil {
		tenantID = uuid.Nil
		for _, t := range tenants {
			if t.ID == *in.TenantID {
				tenantID = t.ID
			}
		}
		if tenantID == uuid.Nil {
			return httpx.Invalid(httpx.Field("tenantId", "not_member", "you are not a member of that business"))
		}
	}
	token, csrf, expires, err := m.insertSession(ctx, ident.ID, &tenantID, auth.KindStaff)
	if err != nil {
		return err
	}
	p, err := m.Auth.LoadPrincipal(ctx, ident.ID, tenantID)
	if err != nil || p == nil {
		return httpx.Unauthenticated()
	}
	p.CSRFToken = csrf
	_ = m.DB.InTenant(ctx, p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Event{TenantID: &tenantID, ActorID: &ident.ID, Action: "session.created",
			TargetType: "identity", TargetID: ident.ID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"ip": c.ClientIP()}})
	})
	me, err := m.buildMe(ctx, p)
	if err != nil {
		return err
	}
	m.Auth.SetSessionCookies(c, token, csrf, m.Cfg.SessionTTL)
	resp := SessionResponse{ExpiresAt: expires, CSRFToken: csrf, Me: me}
	if in.IssueBearerToken {
		resp.Token = &token
	}
	c.JSON(http.StatusCreated, resp)
	return nil
}

func (m *Module) insertSession(ctx context.Context, identityID uuid.UUID, tenantID *uuid.UUID, kind string) (token, csrf string, expires time.Time, err error) {
	token, hash := ids.Token()
	csrf, _ = ids.Token()
	expires = m.Clock.Now().Add(m.Cfg.SessionTTL)
	err = m.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO sessions (id, token_hash, identity_id, tenant_id, kind, csrf_token, expires_at, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, ids.New(), hash, identityID, tenantID, kind, csrf, expires, m.Clock.Now())
		return err
	})
	return
}

func (m *Module) deleteSession(c *gin.Context) error {
	p := auth.FromContext(c)
	err := m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, p.SessionID, m.Clock.Now())
		return err
	})
	if err != nil {
		return err
	}
	m.Auth.ClearSessionCookies(c)
	c.Status(http.StatusNoContent)
	return nil
}

type switchTenantInput struct {
	TenantID uuid.UUID `json:"tenantId" binding:"required"`
}

// switchTenant moves the current session to another tenant the identity belongs to. Clients must
// discard cached private data when the tenant changes.
func (m *Module) switchTenant(c *gin.Context) error {
	var in switchTenantInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	np, err := m.Auth.LoadPrincipal(c.Request.Context(), p.IdentityID, in.TenantID)
	if err != nil {
		return err
	}
	if np == nil {
		return httpx.Invalid(httpx.Field("tenantId", "not_member", "you are not a member of that business"))
	}
	err = m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sessions SET tenant_id = $2 WHERE id = $1`, p.SessionID, in.TenantID)
		return err
	})
	if err != nil {
		return err
	}
	np.SessionID, np.Email, np.FullName, np.CSRFToken = p.SessionID, p.Email, p.FullName, p.CSRFToken
	me, err := m.buildMe(c.Request.Context(), np)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, me)
	return nil
}

// Me describes the caller, the active tenant, permissions, and accessible properties.
type Me struct {
	Identity      IdentityView  `json:"identity"`
	Tenant        TenantRef     `json:"tenant"`
	Role          RoleRef       `json:"role"`
	Permissions   []string      `json:"permissions"`
	AllProperties bool          `json:"allProperties"`
	Properties    []PropertyRef `json:"properties"`
	Tenants       []TenantRef   `json:"tenants"`
	CSRFToken     string        `json:"csrfToken"`
}

type IdentityView struct {
	ID       uuid.UUID `json:"id"`
	Email    string    `json:"email"`
	FullName string    `json:"fullName"`
}

type TenantRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
}

type RoleRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type PropertyRef struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Slug   string    `json:"slug"`
	Status string    `json:"status"`
}

func (m *Module) me(c *gin.Context) error {
	me, err := m.buildMe(c.Request.Context(), auth.FromContext(c))
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, me)
	return nil
}

func (m *Module) identityTenants(ctx context.Context, identityID uuid.UUID) ([]TenantRef, error) {
	var out []TenantRef
	err := m.DB.InIdentity(ctx, identityID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT t.id, t.name, t.slug FROM memberships m JOIN tenants t ON t.id = m.tenant_id
			WHERE m.identity_id = $1 AND m.status = 'active' AND t.status = 'active'
			ORDER BY m.created_at, t.id`, identityID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TenantRef])
		return err
	})
	return out, err
}

func (m *Module) buildMe(ctx context.Context, p *auth.Principal) (*Me, error) {
	me := &Me{
		Identity:      IdentityView{ID: p.IdentityID, Email: p.Email, FullName: p.FullName},
		Role:          RoleRef{ID: p.RoleID, Name: p.RoleName},
		AllProperties: p.AllProperties(),
		CSRFToken:     p.CSRFToken,
		Permissions:   []string{},
	}
	for _, code := range auth.AllPermissions {
		if p.Permissions[code] {
			me.Permissions = append(me.Permissions, code)
		}
	}
	err := m.DB.InTenant(ctx, p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT i.email, i.full_name, t.id, t.name, t.slug FROM identities i, tenants t WHERE i.id = $1 AND t.id = $2`,
			p.IdentityID, p.TenantID).Scan(&me.Identity.Email, &me.Identity.FullName, &me.Tenant.ID, &me.Tenant.Name, &me.Tenant.Slug); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, name, slug, status FROM properties WHERE status <> 'archived' ORDER BY name, id`)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PropertyRef])
		if err != nil {
			return err
		}
		me.Properties = []PropertyRef{}
		for _, pr := range all {
			if p.CanAccessProperty(pr.ID) {
				me.Properties = append(me.Properties, pr)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	me.Tenants, err = m.identityTenants(ctx, p.IdentityID)
	return me, err
}
