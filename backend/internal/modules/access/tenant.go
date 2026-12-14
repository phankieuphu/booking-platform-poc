package access

import (
	"context"
	"encoding/json"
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

// Tenant is the tenant administration view.
type Tenant struct {
	ID        uuid.UUID      `json:"id"`
	Name      string         `json:"name"`
	Slug      string         `json:"slug"`
	Status    string         `json:"status"`
	Branding  map[string]any `json:"branding"`
	Settings  map[string]any `json:"settings"`
	CreatedAt time.Time      `json:"createdAt"`
}

func (m *Module) getTenant(c *gin.Context) error {
	p := auth.FromContext(c)
	var t Tenant
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, name, slug, status, branding, settings, created_at FROM tenants WHERE id = $1`, p.TenantID).
			Scan(&t.ID, &t.Name, &t.Slug, &t.Status, &t.Branding, &t.Settings, &t.CreatedAt)
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, t)
	return nil
}

type brandingInput struct {
	DisplayName  *string `json:"displayName" binding:"omitempty,min=1,max=120"`
	PrimaryColor *string `json:"primaryColor" binding:"omitempty,hexcolor"`
	LogoURL      *string `json:"logoUrl" binding:"omitempty,url,max=500"`
}

type settingsInput struct {
	DefaultCurrency *string `json:"defaultCurrency" binding:"omitempty,currency"`
	DefaultTimezone *string `json:"defaultTimezone" binding:"omitempty,timezone"`
	SupportEmail    *string `json:"supportEmail" binding:"omitempty,email"`
}

type tenantPatch struct {
	Name     *string        `json:"name" binding:"omitempty,min=1,max=200"`
	Branding *brandingInput `json:"branding"`
	Settings *settingsInput `json:"settings"`
}

func mergeJSON(dst map[string]any, src any) map[string]any {
	raw, _ := json.Marshal(src)
	var patch map[string]any
	_ = json.Unmarshal(raw, &patch)
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range patch {
		if v != nil {
			dst[k] = v
		}
	}
	return dst
}

func (m *Module) patchTenant(c *gin.Context) error {
	var in tenantPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	var t Tenant
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT id, name, slug, status, branding, settings, created_at FROM tenants WHERE id = $1 FOR UPDATE`, p.TenantID).
			Scan(&t.ID, &t.Name, &t.Slug, &t.Status, &t.Branding, &t.Settings, &t.CreatedAt); err != nil {
			return err
		}
		if in.Name != nil {
			t.Name = *in.Name
		}
		if in.Branding != nil {
			t.Branding = mergeJSON(t.Branding, in.Branding)
		}
		if in.Settings != nil {
			t.Settings = mergeJSON(t.Settings, in.Settings)
		}
		if _, err := tx.Exec(ctx, `UPDATE tenants SET name = $2, branding = $3, settings = $4, updated_at = now() WHERE id = $1`,
			t.ID, t.Name, t.Branding, t.Settings); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "tenant.updated",
			TargetType: "tenant", TargetID: t.ID.String(), RequestID: httpx.RequestID(c)})
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, t)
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
	c.JSON(http.StatusOK, gin.H{"items": out})
	return nil
}

// Role is a tenant role with its permission codes.
type Role struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"isSystem"`
	Permissions []string  `json:"permissions"`
}

const roleSelect = `
	SELECT r.id, r.name, r.description, r.is_system,
	       coalesce(array_agg(rp.permission_code ORDER BY rp.permission_code) FILTER (WHERE rp.permission_code IS NOT NULL), '{}')
	FROM roles r LEFT JOIN role_permissions rp ON rp.role_id = r.id`

func (m *Module) listRoles(c *gin.Context) error {
	p := auth.FromContext(c)
	var out []Role
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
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
	c.JSON(http.StatusOK, gin.H{"items": out})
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
func checkGrantable(p *auth.Principal, perms []string) error {
	known := map[string]bool{}
	for _, code := range auth.AllPermissions {
		known[code] = true
	}
	for i, code := range perms {
		if !known[code] {
			return httpx.Invalid(httpx.Field("permissions["+strconv.Itoa(i)+"]", "unknown", "unknown permission "+code))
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
	if err := checkGrantable(p, in.Permissions); err != nil {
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
		return tx.QueryRow(ctx, roleSelect+` WHERE r.id = $1 GROUP BY r.id`, id).Scan(&r.ID, &r.Name, &r.Description, &r.IsSystem, &r.Permissions)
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
		if err := checkGrantable(p, *in.Permissions); err != nil {
			return err
		}
		if slices.Contains(p.RoleIDs, id) {
			return httpx.Conflict("SELF_LOCKOUT", "you cannot change the permissions of your own role")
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
			TargetType: "role", TargetID: id.String(), RequestID: httpx.RequestID(c)}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, roleSelect+` WHERE r.id = $1 GROUP BY r.id`, id).Scan(&r.ID, &r.Name, &r.Description, &r.IsSystem, &r.Permissions)
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, r)
	return nil
}

// ---- Staff ----

// StaffMember is a tenant membership with its identity, role, and property assignments.
type StaffMember struct {
	MembershipID uuid.UUID   `json:"membershipId"`
	IdentityID   uuid.UUID   `json:"identityId"`
	Email        string      `json:"email"`
	FullName     string      `json:"fullName"`
	Status       string      `json:"status"`
	Role         RoleRef     `json:"role"`
	PropertyIDs  []uuid.UUID `json:"propertyIds"`
	CreatedAt    time.Time   `json:"createdAt"`
}

const staffSelect = `
	SELECT m.id, i.id, i.email, i.full_name, m.status, r.id, r.name,
	       coalesce(array_agg(pa.property_id ORDER BY pa.property_id) FILTER (WHERE pa.property_id IS NOT NULL), '{}'),
	       m.created_at
	FROM memberships m
	JOIN identities i ON i.id = m.identity_id
	JOIN roles r ON r.tenant_id = m.tenant_id AND r.id = m.role_id
	LEFT JOIN property_assignments pa ON pa.membership_id = m.id
	WHERE m.tenant_id = app_current_tenant()`

func scanStaff(row pgx.Row) (StaffMember, error) {
	var s StaffMember
	err := row.Scan(&s.MembershipID, &s.IdentityID, &s.Email, &s.FullName, &s.Status, &s.Role.ID, &s.Role.Name, &s.PropertyIDs, &s.CreatedAt)
	return s, err
}

func (m *Module) listStaff(c *gin.Context) error {
	p := auth.FromContext(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	var after struct {
		ID uuid.UUID `json:"id"`
	}
	has, err := page.Decode(&after)
	if err != nil {
		return err
	}
	var items []StaffMember
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, staffSelect+` AND ($1::boolean = false OR m.id > $2) GROUP BY m.id, i.id, r.id ORDER BY m.id LIMIT $3`,
			has, after.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StaffMember, error) { return scanStaff(r) })
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(s StaffMember) any { return map[string]any{"id": s.MembershipID} }))
	return nil
}

type staffInput struct {
	Email       string      `json:"email" binding:"required,email,max=320"`
	FullName    string      `json:"fullName" binding:"required,min=1,max=200"`
	Password    string      `json:"password" binding:"required,min=10,max=200"`
	RoleID      uuid.UUID   `json:"roleId" binding:"required"`
	PropertyIDs []uuid.UUID `json:"propertyIds" binding:"max=200"`
}

func (m *Module) rolePermissions(ctx context.Context, tx pgx.Tx, roleID uuid.UUID) ([]string, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM roles WHERE id = $1)`, roleID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, httpx.Invalid(httpx.Field("roleId", "not_found", "role not found"))
	}
	rows, err := tx.Query(ctx, `SELECT permission_code FROM role_permissions WHERE role_id = $1`, roleID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (m *Module) replaceAssignments(ctx context.Context, tx pgx.Tx, tenantID, membershipID uuid.UUID, propertyIDs []uuid.UUID) error {
	var visible int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM properties WHERE id = ANY($1)`, propertyIDs).Scan(&visible); err != nil {
		return err
	}
	if visible != len(dedupe(propertyIDs)) {
		return httpx.Invalid(httpx.Field("propertyIds", "not_found", "one or more properties were not found"))
	}
	if _, err := tx.Exec(ctx, `DELETE FROM property_assignments WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO property_assignments (tenant_id, membership_id, property_id)
		SELECT $1, $2, unnest($3::uuid[]) ON CONFLICT DO NOTHING`, tenantID, membershipID, dedupe(propertyIDs))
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

func (m *Module) createStaff(c *gin.Context) error {
	var in staffInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return err
	}
	var s StaffMember
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		perms, err := m.rolePermissions(ctx, tx, in.RoleID)
		if err != nil {
			return err
		}
		if err := checkGrantable(p, perms); err != nil {
			return err
		}
		// Existing identities (staff of another business) are linked without changing their password.
		var identityID uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM identities WHERE email_normalized = $1`, normalizeEmail(in.Email)).Scan(&identityID)
		if db.IsNoRows(err) {
			identityID = ids.New()
			_, err = tx.Exec(ctx, `INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $3, $4, $5)`,
				identityID, strings.TrimSpace(in.Email), normalizeEmail(in.Email), hash, in.FullName)
		}
		if err != nil {
			return err
		}
		membershipID := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (tenant_id, id, identity_id, role_id) VALUES ($1, $2, $3, $4)`,
			p.TenantID, membershipID, identityID, in.RoleID); err != nil {
			if db.IsUniqueViolation(err, "") {
				return httpx.Conflict(httpx.CodeDuplicate, "that person is already a staff member")
			}
			return err
		}
		if err := m.replaceAssignments(ctx, tx, p.TenantID, membershipID, in.PropertyIDs); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "staff.created",
			TargetType: "membership", TargetID: membershipID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"roleId": in.RoleID, "propertyIds": in.PropertyIDs}}); err != nil {
			return err
		}
		s, err = scanStaff(tx.QueryRow(ctx, staffSelect+` AND m.id = $1 GROUP BY m.id, i.id, r.id`, membershipID))
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, s)
	return nil
}

type staffPatch struct {
	RoleID *uuid.UUID `json:"roleId"`
	Status *string    `json:"status" binding:"omitempty,oneof=active disabled"`
}

func (m *Module) patchStaff(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "membershipId", "staff member")
	if err != nil {
		return err
	}
	var in staffPatch
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p := auth.FromContext(c)
	if id == p.MembershipID {
		return httpx.Conflict("SELF_LOCKOUT", "you cannot change your own role or status")
	}
	var s StaffMember
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		if in.RoleID != nil {
			perms, err := m.rolePermissions(ctx, tx, *in.RoleID)
			if err != nil {
				return err
			}
			if err := checkGrantable(p, perms); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE memberships SET role_id = coalesce($2, role_id), status = coalesce($3, status)
			WHERE id = $1 AND tenant_id = app_current_tenant()`, id, in.RoleID, in.Status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("staff member")
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "staff.updated",
			TargetType: "membership", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"roleId": in.RoleID, "status": in.Status}}); err != nil {
			return err
		}
		s, err = scanStaff(tx.QueryRow(ctx, staffSelect+` AND m.id = $1 GROUP BY m.id, i.id, r.id`, id))
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, s)
	return nil
}

type assignmentsInput struct {
	PropertyIDs []uuid.UUID `json:"propertyIds" binding:"max=200"`
}

func (m *Module) putAssignments(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "membershipId", "staff member")
	if err != nil {
		return err
	}
	var in assignmentsInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.PropertyIDs == nil {
		in.PropertyIDs = []uuid.UUID{}
	}
	p := auth.FromContext(c)
	var s StaffMember
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM memberships WHERE id = $1 AND tenant_id = app_current_tenant())`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return httpx.NotFound("staff member")
		}
		if err := m.replaceAssignments(ctx, tx, p.TenantID, id, in.PropertyIDs); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, ActorID: &p.IdentityID, Action: "staff.assignments_replaced",
			TargetType: "membership", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"propertyIds": in.PropertyIDs}}); err != nil {
			return err
		}
		s, err = scanStaff(tx.QueryRow(ctx, staffSelect+` AND m.id = $1 GROUP BY m.id, i.id, r.id`, id))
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
	ID         uuid.UUID      `json:"id"`
	TenantID   *uuid.UUID     `json:"tenantId"`
	PropertyID *uuid.UUID     `json:"propertyId"`
	ActorID    *uuid.UUID     `json:"actorId"`
	ActorEmail *string        `json:"actorEmail"`
	Action     string         `json:"action"`
	TargetType string         `json:"targetType"`
	TargetID   *string        `json:"targetId"`
	Reason     *string        `json:"reason"`
	Metadata   map[string]any `json:"metadata"`
	RequestID  *string        `json:"requestId"`
	OccurredAt time.Time      `json:"occurredAt"`
}

type auditCursor struct {
	At time.Time `json:"at"`
	ID uuid.UUID `json:"id"`
}

// queryAudit lists audit events newest first with optional filters. tenantFilter is only used on
// the platform path; on the tenant path RLS already restricts rows to the caller's tenant.
func queryAudit(ctx context.Context, tx pgx.Tx, c *gin.Context, tenantFilter *uuid.UUID) (httpx.List[AuditEvent], error) {
	page, err := httpx.ParsePage(c)
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	var cur auditCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	propertyID, err := httpx.QueryUUID(c, "propertyId")
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	from, hasFrom, err := httpx.QueryDate(c, "from", false)
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	to, hasTo, err := httpx.QueryDate(c, "to", false)
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	var fromP, toP *time.Time
	if hasFrom {
		fromP = &from
	}
	if hasTo {
		t := to.AddDate(0, 0, 1)
		toP = &t
	}
	action := c.Query("action")
	rows, err := tx.Query(ctx, `
		SELECT a.id, a.tenant_id, a.property_id, a.actor_identity_id, i.email, a.action, a.target_type, a.target_id,
		       a.reason, a.metadata, a.request_id, a.occurred_at
		FROM audit_events a LEFT JOIN identities i ON i.id = a.actor_identity_id
		WHERE ($1::uuid IS NULL OR a.tenant_id = $1)
		  AND ($2::uuid IS NULL OR a.property_id = $2)
		  AND ($3 = '' OR a.action = $3 OR a.action LIKE $3 || '.%')
		  AND ($4::timestamptz IS NULL OR a.occurred_at >= $4)
		  AND ($5::timestamptz IS NULL OR a.occurred_at < $5)
		  AND ($6::boolean = false OR (a.occurred_at, a.id) < ($7, $8))
		ORDER BY a.occurred_at DESC, a.id DESC LIMIT $9`,
		tenantFilter, propertyID, action, fromP, toP, has, cur.At, cur.ID, page.Limit+1)
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AuditEvent])
	if err != nil {
		return httpx.List[AuditEvent]{}, err
	}
	return httpx.Paginate(items, page.Limit, func(a AuditEvent) any { return auditCursor{At: a.OccurredAt, ID: a.ID} }), nil
}

func (m *Module) listAudit(c *gin.Context) error {
	p := auth.FromContext(c)
	var out httpx.List[AuditEvent]
	err := m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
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
