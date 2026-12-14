package access

import (
	"context"
	"net/http"
	"slices"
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
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// ---- Tenant settings and branding ----

// TenantSettings is the tenant branding and business settings view.
type TenantSettings struct {
	TenantID           uuid.UUID `json:"tenantId"`
	BusinessName       string    `json:"businessName"`
	LegalName          string    `json:"legalName"`
	Slug               string    `json:"slug"`
	SupportEmail       string    `json:"supportEmail"`
	BrandPrimaryColor  string    `json:"brandPrimaryColor"`
	LogoURL            *string   `json:"logoUrl"`
	InvoiceFooterText  *string   `json:"invoiceFooterText"`
	DefaultHoldMinutes int       `json:"defaultHoldMinutes"`
	DefaultCurrency    *string   `json:"defaultCurrency"`
	DefaultTimeZone    *string   `json:"defaultTimeZone"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

const tenantSettingsSelect = `
	SELECT id, name, legal_name, slug, coalesce(settings->>'supportEmail', ''), coalesce(branding->>'brandPrimaryColor', '#1f4b99'),
	       branding->>'logoUrl', settings->>'invoiceFooterText', coalesce((settings->>'defaultHoldMinutes')::int, 10),
	       settings->>'defaultCurrency', settings->>'defaultTimeZone', updated_at
	FROM tenants WHERE id = app_current_tenant()`

func readTenantSettings(ctx context.Context, tx pgx.Tx) (TenantSettings, error) {
	rows, err := tx.Query(ctx, tenantSettingsSelect)
	if err != nil {
		return TenantSettings{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[TenantSettings])
}

func (m *Module) getTenantSettings(c *gin.Context) error {
	var out TenantSettings
	err := m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = readTenantSettings(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

type tenantSettingsPatch struct {
	BusinessName       *string `json:"businessName" binding:"omitempty,min=1,max=200"`
	LegalName          *string `json:"legalName" binding:"omitempty,max=200"`
	SupportEmail       *string `json:"supportEmail" binding:"omitempty,email,max=320"`
	BrandPrimaryColor  *string `json:"brandPrimaryColor" binding:"omitempty,hexcolor"`
	LogoURL            *string `json:"logoUrl" binding:"omitempty,url,max=500"`
	InvoiceFooterText  *string `json:"invoiceFooterText" binding:"omitempty,max=1000"`
	DefaultHoldMinutes *int    `json:"defaultHoldMinutes" binding:"omitempty,min=1,max=60"`
	DefaultCurrency    *string `json:"defaultCurrency" binding:"omitempty,currency"`
	DefaultTimeZone    *string `json:"defaultTimeZone" binding:"omitempty,timezone"`
	// Read-only fields echoed back by clients are accepted and ignored.
	TenantID  *string `json:"tenantId"`
	Slug      *string `json:"slug"`
	UpdatedAt *string `json:"updatedAt"`
}

func (m *Module) patchTenantSettings(c *gin.Context) error {
	var in tenantSettingsPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	branding := map[string]any{}
	if in.BrandPrimaryColor != nil {
		branding["brandPrimaryColor"] = *in.BrandPrimaryColor
	}
	if in.LogoURL != nil {
		branding["logoUrl"] = *in.LogoURL
	}
	settings := map[string]any{}
	for k, v := range map[string]any{"supportEmail": in.SupportEmail, "invoiceFooterText": in.InvoiceFooterText,
		"defaultCurrency": in.DefaultCurrency, "defaultTimeZone": in.DefaultTimeZone} {
		if s := v.(*string); s != nil {
			settings[k] = *s
		}
	}
	if in.DefaultHoldMinutes != nil {
		settings["defaultHoldMinutes"] = *in.DefaultHoldMinutes
	}
	var out TenantSettings
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE tenants SET name = coalesce($2, name), legal_name = coalesce($3, legal_name),
			branding = branding || $4::jsonb, settings = settings || $5::jsonb, updated_at = now() WHERE id = $1`,
			p.TenantID, in.BusinessName, in.LegalName, branding, settings); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "tenant.settings_updated",
			TargetType: "tenant", TargetID: p.TenantID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"branding": branding, "settings": settings}}); err != nil {
			return err
		}
		var err error
		out, err = readTenantSettings(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// ---- Permissions and roles ----

type permissionView struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

func (m *Module) listPermissions(c *gin.Context) error {
	var out []permissionView
	err := m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT code, description FROM permissions ORDER BY code`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[permissionView])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.List[permissionView]{Items: out})
	return nil
}

// Role is RoleDefinition; isSystem is a backend extra.
type Role struct {
	RoleID      uuid.UUID `json:"roleId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	IsSystem    bool      `json:"isSystem"`
}

const roleSelect = `
	SELECT r.id, r.name, r.description,
	       coalesce(array_agg(rp.permission_code ORDER BY rp.permission_code) FILTER (WHERE rp.permission_code IS NOT NULL), '{}'),
	       r.is_system
	FROM roles r LEFT JOIN role_permissions rp ON rp.role_id = r.id`

func (m *Module) listRoles(c *gin.Context) error {
	var out []Role
	err := m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, roleSelect+` GROUP BY r.id ORDER BY r.is_system DESC, r.name`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Role])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.List[Role]{Items: out})
	return nil
}

type roleInput struct {
	Name        string   `json:"name" binding:"required,min=1,max=80"`
	Description string   `json:"description" binding:"max=300"`
	Permissions []string `json:"permissions" binding:"required,max=50,dive,min=3,max=60"`
}

type rolePatch struct {
	Name        *string   `json:"name" binding:"omitempty,min=1,max=80"`
	Description *string   `json:"description" binding:"omitempty,max=300"`
	Permissions *[]string `json:"permissions" binding:"omitempty,max=50,dive,min=3,max=60"`
}

// checkGrantable prevents privilege escalation: a caller can only grant permissions it holds.
func checkGrantable(p *auth.Principal, perms []string, field string) error {
	for i, code := range perms {
		if !slices.Contains(auth.AllPermissions, code) {
			return httpx.Invalid(httpx.Field(field+"["+strconv.Itoa(i)+"]", "unknown", "unknown permission "+code))
		}
		if !p.Can(code) {
			return httpx.Forbidden("you cannot grant a permission you do not hold: " + code)
		}
	}
	return nil
}

func (m *Module) createRole(c *gin.Context) error {
	var in roleInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	if err := checkGrantable(p, in.Permissions, "permissions"); err != nil {
		return err
	}
	var r Role
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		id := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO roles (tenant_id, id, name, description) VALUES ($1, $2, $3, $4)`,
			p.TenantID, id, in.Name, in.Description); err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a role with that name already exists")
			}
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, unnest($3::text[])
			ON CONFLICT DO NOTHING`, p.TenantID, id, in.Permissions); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "role.created",
			TargetType: "role", TargetID: id.String(), RequestID: httpx.RequestID(c), Metadata: map[string]any{"permissions": in.Permissions}}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, roleSelect+` WHERE r.id = $1 GROUP BY r.id`, id).Scan(&r.RoleID, &r.Name, &r.Description, &r.Permissions, &r.IsSystem)
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, r)
	return nil
}

func (m *Module) patchRole(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "roleId", "role")
	if err != nil {
		return err
	}
	var in rolePatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	if in.Permissions != nil {
		if err := checkGrantable(p, *in.Permissions, "permissions"); err != nil {
			return err
		}
		if slices.Contains(p.RoleIDs, id) {
			return httpx.Conflict("SELF_LOCKOUT", "you cannot change the permissions of a role you hold")
		}
	}
	var r Role
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE roles SET name = coalesce($2, name), description = coalesce($3, description) WHERE id = $1`,
			id, in.Name, in.Description)
		if err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "a role with that name already exists")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("role")
		}
		if in.Permissions != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, unnest($3::text[])
				ON CONFLICT DO NOTHING`, p.TenantID, id, *in.Permissions); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "role.updated",
			TargetType: "role", TargetID: id.String(), RequestID: httpx.RequestID(c), Metadata: map[string]any{"permissions": in.Permissions}}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, roleSelect+` WHERE r.id = $1 GROUP BY r.id`, id).Scan(&r.RoleID, &r.Name, &r.Description, &r.Permissions, &r.IsSystem)
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, r)
	return nil
}

// ---- Staff ----

// StaffMember is a tenant membership with identity, roles, effective permissions, and assignments.
type StaffMember struct {
	StaffID             uuid.UUID   `json:"staffId"`
	IdentityID          uuid.UUID   `json:"identityId"`
	FullName            string      `json:"fullName"`
	Email               string      `json:"email"`
	Status              string      `json:"status"`
	RoleIDs             []uuid.UUID `json:"roleIds"`
	RoleNames           []string    `json:"roleNames"`
	Permissions         []string    `json:"permissions"`
	AssignedPropertyIDs []uuid.UUID `json:"assignedPropertyIds"`
	CreatedAt           time.Time   `json:"createdAt"`
}

const staffSelect = `
	SELECT m.id, i.id, i.full_name, i.email, m.status,
	       coalesce((SELECT array_agg(r.id ORDER BY r.name) FROM membership_roles mr JOIN roles r ON r.id = mr.role_id WHERE mr.membership_id = m.id), '{}'),
	       coalesce((SELECT array_agg(r.name ORDER BY r.name) FROM membership_roles mr JOIN roles r ON r.id = mr.role_id WHERE mr.membership_id = m.id), '{}'),
	       coalesce((SELECT array_agg(DISTINCT rp.permission_code ORDER BY rp.permission_code) FROM membership_roles mr
	                 JOIN role_permissions rp ON rp.role_id = mr.role_id WHERE mr.membership_id = m.id), '{}'),
	       coalesce((SELECT array_agg(pa.property_id ORDER BY pa.property_id) FROM property_assignments pa WHERE pa.membership_id = m.id), '{}'),
	       m.created_at
	FROM memberships m JOIN identities i ON i.id = m.identity_id
	WHERE m.tenant_id = app_current_tenant()`

func readStaff(ctx context.Context, tx pgx.Tx, id uuid.UUID) (StaffMember, error) {
	rows, err := tx.Query(ctx, staffSelect+` AND m.id = $1`, id)
	if err != nil {
		return StaffMember{}, err
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[StaffMember])
	if db.IsNoRows(err) {
		return s, httpx.NotFound("staff member")
	}
	return s, err
}

type staffCursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"id"`
}

func (m *Module) listStaff(c *gin.Context) error {
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	status, err := httpx.QueryEnum(c, "status", "active", "disabled", "invited")
	if err != nil {
		return err
	}
	var cur staffCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	var items []StaffMember
	err = m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, staffSelect+`
			AND ($1 = '' OR i.full_name ILIKE '%' || $1 || '%' OR i.email_normalized LIKE '%' || lower($1) || '%')
			AND ($2 = '' OR m.status = $2)
			AND ($3::boolean = false OR (lower(i.full_name), m.id) > ($4, $5))
			ORDER BY lower(i.full_name), m.id LIMIT $6`, q, status, has, cur.Name, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[StaffMember])
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(s StaffMember) any { return staffCursor{strings.ToLower(s.FullName), s.StaffID} }))
	return nil
}

type staffInput struct {
	FullName            string      `json:"fullName" binding:"required,min=1,max=200"`
	Email               string      `json:"email" binding:"required,email,max=320"`
	Password            string      `json:"password" binding:"omitempty,min=10,max=200"`
	RoleIDs             []uuid.UUID `json:"roleIds" binding:"required,min=1,max=10"`
	AssignedPropertyIDs []uuid.UUID `json:"assignedPropertyIds" binding:"max=200"`
}

// rolesPermissions validates role IDs in the tenant and returns the union of their permissions.
func rolesPermissions(ctx context.Context, tx pgx.Tx, roleIDs []uuid.UUID) ([]string, error) {
	var found int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM roles WHERE id = ANY($1)`, roleIDs).Scan(&found); err != nil {
		return nil, err
	}
	if found != len(dedupe(roleIDs)) {
		return nil, httpx.Invalid(httpx.Field("roleIds", "not_found", "one or more roles were not found"))
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT permission_code FROM role_permissions WHERE role_id = ANY($1)`, roleIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func replaceRoles(ctx context.Context, tx pgx.Tx, tenantID, membershipID uuid.UUID, roleIDs []uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM membership_roles WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id) SELECT $1, $2, unnest($3::uuid[])
		ON CONFLICT DO NOTHING`, tenantID, membershipID, dedupe(roleIDs))
	return err
}

func replaceAssignments(ctx context.Context, tx pgx.Tx, tenantID, membershipID uuid.UUID, propertyIDs []uuid.UUID) error {
	propertyIDs = dedupe(propertyIDs)
	var visible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM properties WHERE id = ANY($1)`, propertyIDs).Scan(&visible); err != nil {
		return err
	}
	if visible != len(propertyIDs) {
		return httpx.Invalid(httpx.Field("assignedPropertyIds", "not_found", "one or more properties were not found"))
	}
	if _, err := tx.Exec(ctx, `DELETE FROM property_assignments WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO property_assignments (tenant_id, membership_id, property_id)
		SELECT $1, $2, unnest($3::uuid[]) ON CONFLICT DO NOTHING`, tenantID, membershipID, propertyIDs)
	return err
}

func dedupe(in []uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := []uuid.UUID{}
	for _, id := range in {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// createStaff adds a staff member. An email that already has an identity (staff of another
// business) is linked without changing that person's password or name.
func (m *Module) createStaff(c *gin.Context) error {
	var in staffInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	var s StaffMember
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		perms, err := rolesPermissions(ctx, tx, in.RoleIDs)
		if err != nil {
			return err
		}
		if err := checkGrantable(p, perms, "roleIds"); err != nil {
			return err
		}
		var identityID uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM identities WHERE email_normalized = $1`, normalizeEmail(in.Email)).Scan(&identityID)
		if db.IsNoRows(err) {
			if in.Password == "" {
				return httpx.Invalid(httpx.Field("password", "required", "is required for a new account"))
			}
			hash, herr := auth.HashPassword(in.Password)
			if herr != nil {
				return herr
			}
			identityID = ids.New()
			_, err = tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $3, $4, $5)`,
				identityID, strings.TrimSpace(in.Email), normalizeEmail(in.Email), hash, in.FullName)
		}
		if err != nil {
			return err
		}
		membershipID := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (tenant_id, id, identity_id) VALUES ($1, $2, $3)`,
			p.TenantID, membershipID, identityID); err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "that person is already a staff member")
			}
			return err
		}
		if err := replaceRoles(ctx, tx, p.TenantID, membershipID, in.RoleIDs); err != nil {
			return err
		}
		if err := replaceAssignments(ctx, tx, p.TenantID, membershipID, in.AssignedPropertyIDs); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "staff.created",
			TargetType: "membership", TargetID: membershipID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"roleIds": in.RoleIDs, "assignedPropertyIds": in.AssignedPropertyIDs}}); err != nil {
			return err
		}
		s, err = readStaff(ctx, tx, membershipID)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, s)
	return nil
}

type staffPatch struct {
	FullName            *string      `json:"fullName" binding:"omitempty,min=1,max=200"`
	Status              *string      `json:"status" binding:"omitempty,oneof=active disabled"`
	RoleIDs             *[]uuid.UUID `json:"roleIds" binding:"omitempty,min=1,max=10"`
	AssignedPropertyIDs *[]uuid.UUID `json:"assignedPropertyIds" binding:"omitempty,max=200"`
}

func (m *Module) patchStaff(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "staffId", "staff member")
	if err != nil {
		return err
	}
	var in staffPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	if id == p.MembershipID && (in.Status != nil || in.RoleIDs != nil) {
		return httpx.Conflict("SELF_LOCKOUT", "you cannot change your own roles or status")
	}
	var s StaffMember
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		current, err := readStaff(ctx, tx, id)
		if err != nil {
			return err
		}
		if in.RoleIDs != nil {
			perms, err := rolesPermissions(ctx, tx, *in.RoleIDs)
			if err != nil {
				return err
			}
			if err := checkGrantable(p, perms, "roleIds"); err != nil {
				return err
			}
			if err := replaceRoles(ctx, tx, p.TenantID, id, *in.RoleIDs); err != nil {
				return err
			}
		}
		if in.Status != nil {
			if _, err := tx.Exec(ctx, `UPDATE memberships SET status = $2 WHERE id = $1`, id, *in.Status); err != nil {
				return err
			}
		}
		if in.AssignedPropertyIDs != nil {
			if err := replaceAssignments(ctx, tx, p.TenantID, id, *in.AssignedPropertyIDs); err != nil {
				return err
			}
		}
		if in.FullName != nil && *in.FullName != current.FullName {
			// Identities are shared across tenants; only rename people who belong to this tenant alone.
			var n int
			if err := tx.QueryRow(ctx, `SELECT app_identity_membership_count($1)`, current.IdentityID).Scan(&n); err != nil {
				return err
			}
			if n > 1 {
				return httpx.Conflict("SHARED_IDENTITY", "this person also works for another business; they must update their own name")
			}
			if _, err := tx.Exec(ctx, `UPDATE identities SET full_name = $2 WHERE id = $1`, current.IdentityID, *in.FullName); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "staff.updated",
			TargetType: "membership", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"roleIds": in.RoleIDs, "status": in.Status, "assignedPropertyIds": in.AssignedPropertyIDs}}); err != nil {
			return err
		}
		s, err = readStaff(ctx, tx, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, s)
	return nil
}

// ---- Audit history ----

// AuditEvent is the audit history view.
type AuditEvent struct {
	AuditEventID    uuid.UUID      `json:"auditEventId"`
	TenantID        *uuid.UUID     `json:"tenantId"`
	PropertyID      *uuid.UUID     `json:"propertyId"`
	ActorIdentityID *uuid.UUID     `json:"actorIdentityId"`
	ActorEmail      *string        `json:"actorEmail"`
	Action          string         `json:"action"`
	ResourceType    string         `json:"resourceType"`
	ResourceID      *string        `json:"resourceId"`
	Reason          *string        `json:"reason"`
	RequestID       *string        `json:"requestId"`
	OccurredAt      time.Time      `json:"occurredAt"`
	Metadata        map[string]any `json:"metadata"`
}

type auditCursor struct {
	At time.Time `json:"at"`
	ID uuid.UUID `json:"id"`
}

// queryAudit lists audit events newest first. Filters: tenantId (platform only), propertyId,
// action (exact or prefix "reservation"), actor (email substring), from/to (inclusive dates, UTC).
func queryAudit(ctx context.Context, tx pgx.Tx, c *gin.Context, tenantFilter *uuid.UUID) (httpx.List[AuditEvent], error) {
	var out httpx.List[AuditEvent]
	page, err := httpx.ParsePage(c)
	if err != nil {
		return out, err
	}
	var cur auditCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return out, err
	}
	propertyID, err := httpx.QueryUUID(c, "propertyId")
	if err != nil {
		return out, err
	}
	var bounds [2]*time.Time
	for i, name := range []string{"from", "to"} {
		d, ok, err := httpx.QueryDate(c, name, false)
		if err != nil {
			return out, err
		}
		if ok {
			if i == 1 {
				d = d.AddDate(0, 0, 1)
			}
			bounds[i] = &d
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT a.id, a.tenant_id, a.property_id, a.actor_identity_id, i.email, a.action, a.target_type, a.target_id,
		       a.reason, a.request_id, a.occurred_at, a.metadata
		FROM audit_events a LEFT JOIN identities i ON i.id = a.actor_identity_id
		WHERE ($1::uuid IS NULL OR a.tenant_id = $1)
		  AND ($2::uuid IS NULL OR a.property_id = $2)
		  AND ($3 = '' OR a.action = $3 OR a.action LIKE $3 || '.%')
		  AND ($4 = '' OR i.email_normalized LIKE '%' || lower($4) || '%')
		  AND ($5::timestamptz IS NULL OR a.occurred_at >= $5)
		  AND ($6::timestamptz IS NULL OR a.occurred_at < $6)
		  AND ($7::boolean = false OR (a.occurred_at, a.id) < ($8, $9))
		ORDER BY a.occurred_at DESC, a.id DESC LIMIT $10`,
		tenantFilter, propertyID, strings.TrimSpace(c.Query("action")), strings.TrimSpace(c.Query("actor")),
		bounds[0], bounds[1], has, cur.At, cur.ID, page.Limit+1)
	if err != nil {
		return out, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AuditEvent])
	if err != nil {
		return out, err
	}
	return httpx.Paginate(items, page.Limit, func(a AuditEvent) any { return auditCursor{At: a.OccurredAt, ID: a.AuditEventID} }), nil
}

func (m *Module) listAudit(c *gin.Context) error {
	var out httpx.List[AuditEvent]
	err := m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = queryAudit(ctx, tx, c, nil)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
