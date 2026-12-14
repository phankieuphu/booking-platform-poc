package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Cookie and header names.
const (
	SessionCookie = "hotel_session"
	CSRFCookie    = "csrf_token"
	CSRFHeader    = "X-CSRF-Token"
)

// Session kinds.
const (
	KindStaff    = "staff"
	KindPlatform = "platform"
)

// Authenticator resolves sessions into principals.
type Authenticator struct {
	DB           *db.DB
	Clock        clock.Clock
	CookieSecure bool
}

// SessionToken extracts the token and whether it came from a cookie (cookie auth needs CSRF).
func SessionToken(c *gin.Context) (token string, viaCookie bool) {
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")), false
	}
	if ck, err := c.Cookie(SessionCookie); err == nil && ck != "" {
		return ck, true
	}
	return "", false
}

type sessionRow struct {
	ID       uuid.UUID
	Identity uuid.UUID
	TenantID *uuid.UUID
	Kind     string
	CSRF     string
	Email    string
	FullName string
	Platform bool
	Status   string
}

func (a *Authenticator) loadSession(ctx context.Context, token string) (*sessionRow, error) {
	var s sessionRow
	err := a.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT s.id, s.identity_id, s.tenant_id, s.kind, s.csrf_token, i.email, i.full_name, i.is_platform_admin, i.status
			FROM sessions s JOIN identities i ON i.id = s.identity_id
			WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2`,
			ids.HashToken(token), a.Clock.Now()).
			Scan(&s.ID, &s.Identity, &s.TenantID, &s.Kind, &s.CSRF, &s.Email, &s.FullName, &s.Platform, &s.Status)
	})
	if err != nil {
		if db.IsNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	if s.Status != "active" {
		return nil, nil
	}
	return &s, nil
}

func checkCSRF(c *gin.Context, viaCookie bool, expected string) error {
	if !viaCookie {
		return nil
	}
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return nil
	}
	got := c.GetHeader(CSRFHeader)
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		return httpx.NewError(http.StatusForbidden, httpx.CodeCSRF, "missing or invalid CSRF token")
	}
	return nil
}

// Staff authenticates a staff session and resolves tenant membership, permissions, and property
// assignments from the database on every request.
func (a *Authenticator) Staff() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, viaCookie := SessionToken(c)
		if token == "" {
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		s, err := a.loadSession(c.Request.Context(), token)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if s == nil || s.Kind != KindStaff || s.TenantID == nil {
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		if err := checkCSRF(c, viaCookie, s.CSRF); err != nil {
			httpx.Fail(c, err)
			return
		}
		p, err := a.LoadPrincipal(c.Request.Context(), s.Identity, *s.TenantID)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if p == nil { // membership revoked or tenant suspended
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		p.SessionID, p.Email, p.FullName, p.CSRFToken = s.ID, s.Email, s.FullName, s.CSRF
		c.Set(principalKey, p)
		c.Next()
	}
}

// LoadPrincipal resolves an identity's membership in a tenant. It returns nil when the identity
// has no active membership or the tenant is not active.
func (a *Authenticator) LoadPrincipal(ctx context.Context, identityID, tenantID uuid.UUID) (*Principal, error) {
	p := &Principal{IdentityID: identityID, TenantID: tenantID, Permissions: map[string]bool{}, PropertyIDs: map[uuid.UUID]bool{}}
	found := true
	err := a.DB.InTenant(ctx, db.Scope{TenantID: tenantID, IdentityID: identityID}, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT m.id, t.name,
			       coalesce((SELECT array_agg(r.id ORDER BY r.name) FROM membership_roles mr JOIN roles r ON r.id = mr.role_id
			                 WHERE mr.membership_id = m.id), '{}'),
			       coalesce((SELECT array_agg(r.name ORDER BY r.name) FROM membership_roles mr JOIN roles r ON r.id = mr.role_id
			                 WHERE mr.membership_id = m.id), '{}')
			FROM memberships m JOIN tenants t ON t.id = m.tenant_id
			WHERE m.tenant_id = $1 AND m.identity_id = $2 AND m.status = 'active' AND t.status = 'active'`,
			tenantID, identityID).Scan(&p.MembershipID, &p.TenantName, &p.RoleIDs, &p.RoleNames)
		if db.IsNoRows(err) {
			found = false
			return nil
		}
		if err != nil {
			return err
		}
		perms, err := collectStrings(ctx, tx, `SELECT DISTINCT rp.permission_code FROM membership_roles mr
			JOIN role_permissions rp ON rp.role_id = mr.role_id WHERE mr.membership_id = $1`, p.MembershipID)
		if err != nil {
			return err
		}
		for _, code := range perms {
			p.Permissions[code] = true
		}
		rows, err := tx.Query(ctx, `SELECT property_id FROM property_assignments WHERE membership_id = $1`, p.MembershipID)
		if err != nil {
			return err
		}
		propIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range propIDs {
			p.PropertyIDs[id] = true
		}
		return nil
	})
	if err != nil || !found {
		return nil, err
	}
	return p, nil
}

func collectStrings(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Platform authenticates a platform-administrator session.
func (a *Authenticator) Platform() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, viaCookie := SessionToken(c)
		if token == "" {
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		s, err := a.loadSession(c.Request.Context(), token)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if s == nil || s.Kind != KindPlatform || !s.Platform {
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		if err := checkCSRF(c, viaCookie, s.CSRF); err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Set(principalKey, &Principal{SessionID: s.ID, IdentityID: s.Identity, Email: s.Email, FullName: s.FullName,
			IsPlatformAdmin: true, CSRFToken: s.CSRF, Permissions: map[string]bool{}})
		c.Next()
	}
}

// Any authenticates either a staff or a platform session (used by /me and sign-out).
func (a *Authenticator) Any() gin.HandlerFunc {
	staff, platform := a.Staff(), a.Platform()
	return func(c *gin.Context) {
		token, _ := SessionToken(c)
		if token == "" {
			httpx.Fail(c, httpx.Unauthenticated())
			return
		}
		s, err := a.loadSession(c.Request.Context(), token)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if s != nil && s.Kind == KindPlatform {
			platform(c)
			return
		}
		staff(c)
	}
}

// Require rejects callers without a permission with 403. It must run after Staff().
func Require(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !FromContext(c).Can(perm) {
			httpx.Fail(c, httpx.Forbidden("missing permission "+perm))
			return
		}
		c.Next()
	}
}

// PropertyScope resolves :propertyId. Properties outside the caller's tenant (hidden by RLS) and
// properties the caller is not assigned to both yield 404, so their existence is not revealed.
func (a *Authenticator) PropertyScope() gin.HandlerFunc {
	return func(c *gin.Context) {
		p := FromContext(c)
		id, err := uuid.Parse(c.Param("propertyId"))
		if err != nil || !p.CanAccessProperty(id) {
			httpx.Fail(c, httpx.NotFound("property"))
			return
		}
		var prop *Property
		err = a.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
			var e error
			prop, e = LoadProperty(ctx, tx, id)
			return e
		})
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if prop == nil || prop.Status == "archived" {
			httpx.Fail(c, httpx.NotFound("property"))
			return
		}
		SetProperty(c, prop)
		c.Next()
	}
}

// LoadProperty reads the property context visible in the current transaction (nil if hidden).
func LoadProperty(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Property, error) {
	var p Property
	var checkIn, checkOut, cutoff, arrivalCutoff string
	err := tx.QueryRow(ctx, `
		SELECT id, tenant_id, name, slug, status, currency, timezone, hold_minutes, tax_rate_bps,
		       to_char(check_in_time, 'HH24:MI'), to_char(check_out_time, 'HH24:MI'), to_char(no_show_cutoff_time, 'HH24:MI'), to_char(arrival_cutoff_time, 'HH24:MI')
		FROM properties WHERE id = $1`, id).
		Scan(&p.ID, &p.TenantID, &p.Name, &p.Slug, &p.Status, &p.Currency, &p.Timezone, &p.HoldMinutes, &p.TaxRateBps,
			&checkIn, &checkOut, &cutoff, &arrivalCutoff)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if p.Location, err = time.LoadLocation(p.Timezone); err != nil {
		p.Location = time.UTC
	}
	p.CheckInTime, _ = dates.ParseClock(checkIn)
	p.CheckOutTime, _ = dates.ParseClock(checkOut)
	p.NoShowCutoff, _ = dates.ParseClock(cutoff)
	p.ArrivalCutoff, _ = dates.ParseClock(arrivalCutoff)
	return &p, nil
}

// BusinessDate returns the property-local business date at now.
func (p *Property) BusinessDate(now time.Time) time.Time { return dates.BusinessDate(now, p.Location) }

// SetSessionCookies writes the HttpOnly session cookie and the readable CSRF cookie.
func (a *Authenticator) SetSessionCookies(c *gin.Context, token, csrf string, ttl time.Duration) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookie, token, int(ttl.Seconds()), "/", "", a.CookieSecure, true)
	c.SetCookie(CSRFCookie, csrf, int(ttl.Seconds()), "/", "", a.CookieSecure, false)
}

// ClearSessionCookies removes both cookies.
func (a *Authenticator) ClearSessionCookies(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookie, "", -1, "/", "", a.CookieSecure, true)
	c.SetCookie(CSRFCookie, "", -1, "/", "", a.CookieSecure, false)
}
