// Package access implements business registration, sessions, tenant administration (settings,
// branding, staff, roles, property assignments, audit history), and the platform-admin API.
package access

import (
	"context"
	"net/http"
	"regexp"
	"strings"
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

// Module wires the access endpoints.
type Module struct{ app.Deps }

type registerInput struct {
	BusinessName    string `json:"businessName" binding:"required,min=1,max=200"`
	LegalName       string `json:"legalName" binding:"max=200"`
	BusinessSlug    string `json:"businessSlug" binding:"omitempty,slug"`
	OwnerFullName   string `json:"ownerFullName" binding:"required,min=1,max=200"`
	OwnerEmail      string `json:"ownerEmail" binding:"required,email,max=320"`
	OwnerPassword   string `json:"ownerPassword" binding:"required,min=10,max=200"`
	DefaultCurrency string `json:"defaultCurrency" binding:"omitempty,currency"`
	DefaultTimeZone string `json:"defaultTimeZone" binding:"omitempty,timezone"`
}

// RegisterResult is returned by POST /businesses.
type RegisterResult struct {
	TenantID     uuid.UUID `json:"tenantId"`
	OwnerID      uuid.UUID `json:"ownerId"`
	BusinessName string    `json:"businessName"`
	Slug         string    `json:"slug"`
	MembershipID uuid.UUID `json:"membershipId"`
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify derives a URL slug from a business or property name.
func Slugify(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if len(s) < 2 {
		s = "business"
	}
	return s
}

func (m *Module) register(c *gin.Context) error {
	if !m.Cache.Allow(c.Request.Context(), "register:"+c.ClientIP(), m.Cfg.RegisterRateLimit, time.Hour) {
		return httpx.NewError(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many registrations, try again later")
	}
	var in registerInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	settings, err := m.platformSettings(c.Request.Context())
	if err != nil {
		return err
	}
	if !settings.AllowNewTenantRegistrations {
		return httpx.NewError(http.StatusForbidden, "REGISTRATION_CLOSED", "business registration is currently closed")
	}
	res, err := m.Register(c.Request.Context(), in, httpx.RequestID(c))
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, res)
	return nil
}

// Register creates a tenant, its default roles, and the owner identity and membership atomically.
// Without an explicit slug one is derived from the business name, with a random suffix on collision.
func (m *Module) Register(ctx context.Context, in registerInput, requestID string) (*RegisterResult, error) {
	hash, err := auth.HashPassword(in.OwnerPassword)
	if err != nil {
		return nil, err
	}
	explicit := in.BusinessSlug != ""
	slug := in.BusinessSlug
	if !explicit {
		slug = Slugify(in.BusinessName)
	}
	for attempt := 0; ; attempt++ {
		res, err := m.registerOnce(ctx, in, slug, hash, requestID)
		if err == nil || explicit || attempt >= 4 || !db.IsUniqueViolation(err, "tenants_slug_key") {
			if db.IsUniqueViolation(err, "tenants_slug_key") {
				return nil, httpx.Conflict("SLUG_TAKEN", "that business slug is already in use").
					With("fieldErrors", []httpx.FieldError{httpx.Field("businessSlug", "taken", "is already in use")})
			}
			return res, err
		}
		suffix, _ := ids.Token()
		slug = Slugify(in.BusinessName) + "-" + strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(suffix))[:5]
	}
}

func (m *Module) registerOnce(ctx context.Context, in registerInput, slug, hash, requestID string) (*RegisterResult, error) {
	res := &RegisterResult{TenantID: ids.New(), OwnerID: ids.New(), MembershipID: ids.New(), BusinessName: in.BusinessName, Slug: slug}
	settings := map[string]any{}
	if in.DefaultCurrency != "" {
		settings["defaultCurrency"] = in.DefaultCurrency
	}
	if in.DefaultTimeZone != "" {
		settings["defaultTimeZone"] = in.DefaultTimeZone
	}
	err := m.DB.InTenant(ctx, db.Scope{TenantID: res.TenantID, IdentityID: res.OwnerID}, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tenants (id, name, legal_name, slug, settings) VALUES ($1, $2, $3, $4, $5)`,
			res.TenantID, in.BusinessName, in.LegalName, slug, settings); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $3, $4, $5)`,
			res.OwnerID, strings.TrimSpace(in.OwnerEmail), normalizeEmail(in.OwnerEmail), hash, in.OwnerFullName); err != nil {
			if db.IsUniqueViolation(err, "identities_email_normalized_key") {
				return httpx.Conflict("EMAIL_TAKEN", "an account with that email already exists; sign in to continue").
					With("fieldErrors", []httpx.FieldError{httpx.Field("ownerEmail", "taken", "is already registered")})
			}
			return err
		}
		roleIDs, err := CreateSystemRoles(ctx, tx, res.TenantID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (tenant_id, id, identity_id) VALUES ($1, $2, $3)`,
			res.TenantID, res.MembershipID, res.OwnerID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ($1, $2, $3)`,
			res.TenantID, res.MembershipID, roleIDs["Owner"]); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{TenantID: &res.TenantID, ActorID: &res.OwnerID,
			Action: "tenant.registered", TargetType: "tenant", TargetID: res.TenantID.String(), RequestID: requestID,
			Metadata: map[string]any{"slug": slug}})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// CreateSystemRoles inserts the default role templates for a tenant and returns IDs by name.
func CreateSystemRoles(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (map[string]uuid.UUID, error) {
	out := map[string]uuid.UUID{}
	for _, r := range auth.SystemRoles() {
		id := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO roles (tenant_id, id, name, description, is_system) VALUES ($1, $2, $3, $4, true)`,
			tenantID, id, r.Name, r.Description); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, unnest($3::text[])`,
			tenantID, id, r.Permissions); err != nil {
			return nil, err
		}
		out[r.Name] = id
	}
	return out, nil
}
