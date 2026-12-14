package access

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Routes registers the access endpoints. public is unauthenticated, staff carries Staff(),
// platform carries Platform().
func (m *Module) Routes(public, staff, platform *gin.RouterGroup) {
	h := httpx.Handle
	public.POST("/businesses", h(m.register))
	public.POST("/sessions", h(m.createSession))
	public.POST("/platform/sessions", h(m.createPlatformSession))

	staff.GET("/me", h(m.me))
	staff.DELETE("/sessions/current", h(m.deleteSession))
	staff.PATCH("/sessions/current", h(m.switchTenant))
	staff.GET("/tenant", h(m.getTenant))
	staff.PATCH("/tenant", auth.Require(auth.PermTenantManage), h(m.patchTenant))
	staff.GET("/permissions", h(m.listPermissions))
	staff.GET("/roles", auth.Require(auth.PermStaffManage), h(m.listRoles))
	staff.POST("/roles", auth.Require(auth.PermRolesManage), h(m.createRole))
	staff.PATCH("/roles/:roleId", auth.Require(auth.PermRolesManage), h(m.patchRole))
	staff.GET("/staff", auth.Require(auth.PermStaffManage), h(m.listStaff))
	staff.POST("/staff", auth.Require(auth.PermStaffManage), h(m.createStaff))
	staff.PATCH("/staff/:membershipId", auth.Require(auth.PermStaffManage), h(m.patchStaff))
	staff.PUT("/staff/:membershipId/property-assignments", auth.Require(auth.PermStaffManage), h(m.putAssignments))
	staff.GET("/audit-events", auth.Require(auth.PermAuditRead), h(m.listAudit))

	platform.GET("/me", h(m.platformMe))
	platform.DELETE("/sessions/current", h(m.deleteSession))
	platform.GET("/tenants", h(m.platformTenants))
	platform.GET("/tenants/:tenantId", h(m.platformTenantDetail))
	platform.GET("/properties", h(m.platformProperties))
	platform.GET("/audit-events", h(m.platformAuditEvents))
	platform.GET("/settings", h(m.getPlatformSettings))
	platform.PATCH("/settings", h(m.patchPlatformSettings))
}
