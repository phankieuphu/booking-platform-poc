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
	Scope            string     `json:"scope" binding:"omitempty,oneof=platform hotel"`
	TenantID         *uuid.UUID `json:"tenantId"`
	IssueBearerToken bool       `json:"issueBearerToken"`
}

// AssignedProperty is a property the caller may work in.
type AssignedProperty struct {
	PropertyID uuid.UUID `json:"propertyId"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Currency   string    `json:"currency"`
	TimeZone   string    `json:"timeZone"`
	Published  bool      `json:"published"`
}

// TenantRef is a tenant the identity belongs to (tenant switcher).
type TenantRef struct {
	TenantID uuid.UUID `json:"tenantId"`
	Name     string    `json:"name"`
}

// Me is SessionMeResponse: the caller, the active tenant, permissions, and accessible properties.
// allProperties, tenants, csrfToken, expiresAt, and token are backend extras.
type Me struct {
	IdentityID         uuid.UUID          `json:"identityId"`
	Email              string             `json:"email"`
	FullName           string             `json:"fullName"`
	TenantID           *uuid.UUID         `json:"tenantId"`
	TenantName         *string            `json:"tenantName"`
	IsPlatformAdmin    bool               `json:"isPlatformAdmin"`
	RoleNames          []string           `json:"roleNames"`
	Permissions        []string           `json:"permissions"`
	AssignedProperties []AssignedProperty `json:"assignedProperties"`
	AllProperties      bool               `json:"allProperties"`
	Tenants            []TenantRef        `json:"tenants"`
	CSRFToken          string             `json:"csrfToken"`
	ExpiresAt          *time.Time         `json:"expiresAt,omitempty"`
	Token              *string            `json:"token,omitempty"`
}

type identityRow struct {
	ID       uuid.UUID
	Hash     string
	Platform bool
	Status   string
	Email    string
	FullName string
}

func invalidCredentials() error {
	return httpx.NewError(http.StatusUnauthorized, "INVALID_CREDENTIALS", "email or password is incorrect")
}

func (m *Module) checkCredentials(ctx context.Context, email, password string) (*identityRow, error) {
	var r identityRow
	err := m.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, password_hash, is_platform_admin, status, email, full_name FROM identities WHERE email_normalized = $1`,
			normalizeEmail(email)).Scan(&r.ID, &r.Hash, &r.Platform, &r.Status, &r.Email, &r.FullName)
	})
	if err != nil && !db.IsNoRows(err) {
		return nil, err
	}
	if !auth.CheckPassword(r.Hash, password) || r.Status != "active" {
		return nil, invalidCredentials()
	}
	return &r, nil
}

func (m *Module) loginLimited(c *gin.Context, email string) error {
	if !m.Cache.Allow(c.Request.Context(), "login:"+c.ClientIP()+":"+normalizeEmail(email), m.Cfg.LoginRateLimit, 15*time.Minute) {
		return httpx.NewError(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many sign-in attempts, try again later")
	}
	return nil
}

// createSession signs in. scope=platform creates a platform-administrator session; otherwise a
// staff session bound to one tenant (tenantId, or the earliest active membership).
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
	if in.Scope == "platform" {
		return m.startPlatformSession(c, ident, in.IssueBearerToken)
	}
	ctx := c.Request.Context()
	tenants, err := m.identityTenants(ctx, ident.ID)
	if err != nil {
		return err
	}
	if len(tenants) == 0 {
		if ident.Platform && in.Scope == "" {
			return m.startPlatformSession(c, ident, in.IssueBearerToken)
		}
		return httpx.NewError(http.StatusForbidden, "NO_ACTIVE_MEMBERSHIP", "this account has no active business membership")
	}
	tenantID := tenants[0].TenantID
	if in.TenantID != nil {
		tenantID = uuid.Nil
		for _, t := range tenants {
			if t.TenantID == *in.TenantID {
				tenantID = t.TenantID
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
	p.Email, p.FullName, p.CSRFToken = ident.Email, ident.FullName, csrf
	if err := m.DB.InTenant(ctx, p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		return audit.Record(ctx, tx, audit.Event{TenantID: &tenantID, ActorID: &ident.ID, Action: "session.created",
			TargetType: "identity", TargetID: ident.ID.String(), RequestID: httpx.RequestID(c), Metadata: map[string]any{"ip": c.ClientIP()}})
	}); err != nil {
		return err
	}
	me, err := m.buildMe(ctx, p)
	if err != nil {
		return err
	}
	m.Auth.SetSessionCookies(c, token, csrf, m.Cfg.SessionTTL)
	me.ExpiresAt = &expires
	if in.IssueBearerToken {
		me.Token = &token
	}
	c.JSON(http.StatusCreated, me)
	return nil
}

func (m *Module) startPlatformSession(c *gin.Context, ident *identityRow, bearer bool) error {
	if !ident.Platform {
		return invalidCredentials()
	}
	token, csrf, expires, err := m.insertSession(c.Request.Context(), ident.ID, nil, auth.KindPlatform)
	if err != nil {
		return err
	}
	if err := m.platformAudit(c, ident.ID, "platform.session.created", "identity", ident.ID.String(), nil); err != nil {
		return err
	}
	m.Auth.SetSessionCookies(c, token, csrf, m.Cfg.SessionTTL)
	me := platformMe(&auth.Principal{IdentityID: ident.ID, Email: ident.Email, FullName: ident.FullName, CSRFToken: csrf})
	me.ExpiresAt = &expires
	if bearer {
		me.Token = &token
	}
	c.JSON(http.StatusCreated, me)
	return nil
}

func platformMe(p *auth.Principal) *Me {
	return &Me{IdentityID: p.IdentityID, Email: p.Email, FullName: p.FullName, IsPlatformAdmin: true,
		RoleNames: []string{"Platform administrator"}, Permissions: []string{auth.PermPlatformAdmin},
		AssignedProperties: []AssignedProperty{}, Tenants: []TenantRef{}, CSRFToken: p.CSRFToken}
}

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
	return m.startPlatformSession(c, ident, in.IssueBearerToken)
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

// switchTenant moves the current staff session to another tenant the identity belongs to. Clients
// must discard cached private data when the tenant changes.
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
	if err := m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sessions SET tenant_id = $2 WHERE id = $1`, p.SessionID, in.TenantID)
		return err
	}); err != nil {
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

func (m *Module) me(c *gin.Context) error {
	p := auth.FromContext(c)
	if p.IsPlatformAdmin {
		c.JSON(http.StatusOK, platformMe(p))
		return nil
	}
	me, err := m.buildMe(c.Request.Context(), p)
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
			SELECT t.id, t.name FROM memberships m JOIN tenants t ON t.id = m.tenant_id
			WHERE m.identity_id = $1 AND m.status = 'active' AND t.status = 'active'
			ORDER BY m.created_at, t.id`, identityID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TenantRef])
		return err
	})
	if out == nil {
		out = []TenantRef{}
	}
	return out, err
}

func (m *Module) buildMe(ctx context.Context, p *auth.Principal) (*Me, error) {
	tenantID, tenantName := p.TenantID, p.TenantName
	me := &Me{IdentityID: p.IdentityID, Email: p.Email, FullName: p.FullName, TenantID: &tenantID, TenantName: &tenantName,
		RoleNames: p.RoleNames, Permissions: []string{}, AllProperties: p.AllProperties(), CSRFToken: p.CSRFToken,
		AssignedProperties: []AssignedProperty{}}
	if me.RoleNames == nil {
		me.RoleNames = []string{}
	}
	for _, code := range auth.AllPermissions {
		if p.Permissions[code] {
			me.Permissions = append(me.Permissions, code)
		}
	}
	err := m.DB.InTenant(ctx, p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT email, full_name FROM identities WHERE id = $1`, p.IdentityID).Scan(&me.Email, &me.FullName); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, name, slug, currency, timezone, status = 'published' FROM properties
			WHERE status <> 'archived' ORDER BY name, id`)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AssignedProperty])
		if err != nil {
			return err
		}
		for _, pr := range all {
			if p.CanAccessProperty(pr.PropertyID) {
				me.AssignedProperties = append(me.AssignedProperties, pr)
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
