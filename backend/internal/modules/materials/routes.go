// Package materials manages the material catalogue, suppliers, storage locations, departments,
// stock balances, the append-only movement ledger, thresholds, and low-stock alerts.
package materials

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
)

// Module wires materials endpoints.
type Module struct{ app.Deps }

// Routes registers materials endpoints. staff is tenant-scoped; prop is property-scoped.
func (m *Module) Routes(staff, prop *gin.RouterGroup) {}
