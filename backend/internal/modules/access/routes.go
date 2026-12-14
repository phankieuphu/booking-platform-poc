package access

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Routes registers the access endpoints. public is unauthenticated, anySession accepts staff or
// platform sessions, staff carries Staff(), platform carries Platform().
func (m *Module) Routes(public, anySession, staff, platform *gin.RouterGroup) {
	h := httpx.Handle
	public.POST("/businesses", h(m.register))
	public.POST("/sessions", h(m.createSession))
	public.POST("/platform/sessions", h(m.createPlatformSession))

	anySession.GET("/me", h(m.me))
	anySession.DELETE("/sessions/current", h(m.deleteSession))
	staff.PATCH("/sessions/current", h(m.switchTenant))

	staff.GET("/tenant/settings", auth.Require(auth.PermTenantSettingsRead), h(m.getTenantSettings))
	staff.PATCH("/tenant/settings", auth.Require(auth.PermTenantSettingsWrite), h(m.patchTenantSettings))
	staff.GET("/tenant/permissions", auth.Require(auth.PermStaffRead), h(m.listPermissions))
	staff.GET("/tenant/roles", auth.Require(auth.PermStaffRead), h(m.listRoles))
	staff.POST("/tenant/roles", auth.Require(auth.PermStaffWrite), h(m.createRole))
	staff.PATCH("/tenant/roles/:roleId", auth.Require(auth.PermStaffWrite), h(m.patchRole))
	staff.GET("/tenant/staff", auth.Require(auth.PermStaffRead), h(m.listStaff))
	staff.POST("/tenant/staff", auth.Require(auth.PermStaffWrite), h(m.createStaff))
	staff.PATCH("/tenant/staff/:staffId", auth.Require(auth.PermStaffWrite), h(m.patchStaff))
	staff.GET("/tenant/audit-events", auth.Require(auth.PermAuditRead), h(m.listAudit))

	platform.GET("/tenants", h(m.platformTenants))
	platform.GET("/tenants/:tenantId", h(m.platformTenantDetail))
	platform.GET("/properties", h(m.platformProperties))
	platform.GET("/audit-events", h(m.platformAuditEvents))
	platform.GET("/settings", h(m.getPlatformSettings))
	platform.PATCH("/settings", h(m.patchPlatformSettings))
}
