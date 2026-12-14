// Package materials manages the material catalogue, suppliers, storage locations, departments,
// stock balances, the append-only movement ledger, thresholds, and low-stock alerts.
package materials

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Module wires materials endpoints.
type Module struct{ app.Deps }

// Routes registers materials endpoints. All routes are property-scoped (the portal contract);
// staff is accepted for symmetry with other modules.
func (m *Module) Routes(_, prop *gin.RouterGroup) {
	h := httpx.Handle
	read := auth.Require(auth.PermInventoryRead)
	write := auth.Require(auth.PermInventoryWrite)

	prop.GET("/materials", read, h(m.listMaterials))
	prop.POST("/materials", write, h(m.createMaterial))
	prop.PATCH("/materials/:materialId", write, h(m.patchMaterial))
	prop.GET("/suppliers", read, h(m.listSuppliers))
	prop.POST("/suppliers", write, h(m.createSupplier))
	prop.GET("/storage-locations", read, h(func(c *gin.Context) error { return listCodeNamed[StorageLocation](m, c, "storage_locations") }))
	prop.POST("/storage-locations", write, h(func(c *gin.Context) error {
		return createCodeNamed[StorageLocation](m, c, "storage_locations", "storage_location")
	}))
	prop.GET("/departments", read, h(func(c *gin.Context) error { return listCodeNamed[Department](m, c, "departments") }))
	prop.POST("/departments", write, h(func(c *gin.Context) error { return createCodeNamed[Department](m, c, "departments", "department") }))
	prop.GET("/stock-balances", read, h(m.listBalances))
	prop.GET("/stock-movements", read, h(m.listMovements))
	prop.POST("/stock-movements", write, h(m.createMovement))
	prop.GET("/low-stock-alerts", read, h(m.lowStockAlerts))
}
