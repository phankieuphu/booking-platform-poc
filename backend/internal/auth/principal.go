package auth

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
)

// Principal is the authenticated caller, resolved server-side on every request.
type Principal struct {
	SessionID       uuid.UUID
	IdentityID      uuid.UUID
	Email           string
	FullName        string
	IsPlatformAdmin bool
	TenantID        uuid.UUID
	MembershipID    uuid.UUID
	TenantName      string
	RoleIDs         []uuid.UUID
	RoleNames       []string
	Permissions     map[string]bool
	PropertyIDs     map[uuid.UUID]bool
	CSRFToken       string
}

// Can reports whether the principal holds a permission.
func (p *Principal) Can(perm string) bool { return p != nil && p.Permissions[perm] }

// AllProperties reports tenant-wide property access.
func (p *Principal) AllProperties() bool { return p.Can(PermPropertiesAll) }

// CanAccessProperty reports whether a property is in the principal's assigned set.
func (p *Principal) CanAccessProperty(id uuid.UUID) bool {
	return p != nil && (p.AllProperties() || p.PropertyIDs[id])
}

// Scope returns the database scope for tenant transactions.
func (p *Principal) Scope() db.Scope { return db.Scope{TenantID: p.TenantID, IdentityID: p.IdentityID} }

// Property is the resolved property context for /properties/{propertyId} routes.
type Property struct {
	ID            uuid.UUID
	TenantID      uuid.UUID
	Name          string
	Slug          string
	Status        string
	Currency      string
	Location      *time.Location
	Timezone      string
	HoldMinutes   int
	TaxRateBps    int64
	CheckInTime   time.Duration
	CheckOutTime  time.Duration
	NoShowCutoff  time.Duration
	ArrivalCutoff time.Duration
}

const (
	principalKey = "auth.principal"
	propertyKey  = "auth.property"
)

// FromContext returns the request principal (nil for anonymous requests).
func FromContext(c *gin.Context) *Principal {
	if v, ok := c.Get(principalKey); ok {
		return v.(*Principal)
	}
	return nil
}

// PropertyFrom returns the resolved property for property-scoped routes.
func PropertyFrom(c *gin.Context) *Property {
	if v, ok := c.Get(propertyKey); ok {
		return v.(*Property)
	}
	return nil
}

// SetProperty stores a resolved property on the context (also used by public routes).
func SetProperty(c *gin.Context, p *Property) { c.Set(propertyKey, p) }
