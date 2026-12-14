// Package access implements business registration, sessions, tenant administration (branding,
// settings, staff, roles, property assignments, audit history), and the platform-admin API.
package access

import (
	"context"
	"net/http"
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

type ownerInput struct {
	FullName string `json:"fullName" binding:"required,min=1,max=200"`
	Email    string `json:"email" binding:"required,email,max=320"`
	Password string `json:"password" binding:"required,min=10,max=200"`
}

type registerInput struct {
	BusinessName string     `json:"businessName" binding:"required,min=1,max=200"`
	BusinessSlug string     `json:"businessSlug" binding:"required,slug"`
	Owner        ownerInput `json:"owner" binding:"required"`
}

// RegisterResult is returned by POST /businesses.
type RegisterResult struct {
	TenantID        uuid.UUID `json:"tenantId"`
	OwnerIdentityID uuid.UUID `json:"ownerIdentityId"`
	MembershipID    uuid.UUID `json:"membershipId"`
	OwnerRoleID     uuid.UUID `json:"ownerRoleId"`
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (m *Module) register(c *gin.Context) error {
	if !m.Cache.Allow(c.Request.Context(), "register:"+c.ClientIP(), 20, time.Hour) {
		return httpx.NewError(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many registrations, try again later")
	}
	var in registerInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	open, err := m.registrationOpen(c.Request.Context())
	if err != nil {
		return err
	}
	if !open {
		return httpx.Forbidden("business registration is currently closed")
	}
	res, err := m.Register(c.Request.Context(), in.BusinessName, in.BusinessSlug, in.Owner.FullName, in.Owner.Email, in.Owner.Password, httpx.RequestID(c))
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, res)
	return nil
}

func (m *Module) registrationOpen(ctx context.Context) (bool, error) {
	open := true
	err := m.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT (value #>> '{}')::boolean FROM platform_settings WHERE key = 'registration_open'`).Scan(&open)
		if db.IsNoRows(err) {
			return nil
		}
		return err
	})
	return open, err
}

// Register creates a tenant, its default roles, and the owner identity and membership atomically.
func (m *Module) Register(ctx context.Context, name, slug, ownerName, email, password, requestID string) (*RegisterResult, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	res := &RegisterResult{TenantID: ids.New(), OwnerIdentityID: ids.New(), MembershipID: ids.New()}
	scope := db.Scope{TenantID: res.TenantID, IdentityID: res.OwnerIdentityID}
	err = m.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tenants (id, name, slug, branding) VALUES ($1, $2, $3, $4)`,
			res.TenantID, name, slug, map[string]any{"displayName": name}); err != nil {
			if db.IsUniqueViolation(err, "tenants_slug_key") {
				return httpx.Conflict("slug_taken", "that business slug is already in use").
					With("fieldErrors", []httpx.FieldError{httpx.Field("businessSlug", "taken", "is already in use")})
			}
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $3, $4, $5)`,
			res.OwnerIdentityID, strings.TrimSpace(email), normalizeEmail(email), hash, ownerName); err != nil {
			if db.IsUniqueViolation(err, "identities_email_normalized_key") {
				return httpx.Conflict("email_taken", "an account with that email already exists; sign in to continue").
					With("fieldErrors", []httpx.FieldError{httpx.Field("owner.email", "taken", "is already registered")})
			}
			return err
		}
		roleIDs, err := CreateSystemRoles(ctx, tx, res.TenantID)
		if err != nil {
			return err
		}
		res.OwnerRoleID = roleIDs["Owner"]
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (tenant_id, id, identity_id, role_id) VALUES ($1, $2, $3, $4)`,
			res.TenantID, res.MembershipID, res.OwnerIdentityID, res.OwnerRoleID); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{TenantID: &res.TenantID, ActorID: &res.OwnerIdentityID,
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
