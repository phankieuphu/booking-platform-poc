package billing

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
)

// Module wires billing endpoints.
type Module struct {
	app.Deps
	Payments *Payments
}

// Routes registers billing endpoints on the property-scoped group.
func (m *Module) Routes(prop *gin.RouterGroup) {}
