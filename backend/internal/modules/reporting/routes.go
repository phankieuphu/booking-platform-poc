// Package reporting derives dashboards and reports from committed allocations, room blocks, and
// posted financial entries.
package reporting

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
)

// Module wires reporting endpoints.
type Module struct{ app.Deps }

// Routes registers reporting endpoints on the property-scoped group.
func (m *Module) Routes(prop *gin.RouterGroup) {}
