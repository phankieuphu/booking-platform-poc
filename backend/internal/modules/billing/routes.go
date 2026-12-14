package billing

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Module wires billing endpoints.
type Module struct {
	app.Deps
	Payments *Payments
}

// Routes registers billing endpoints on the property-scoped group.
func (m *Module) Routes(prop *gin.RouterGroup) {
	h := httpx.Handle
	read := auth.Require(auth.PermBillingRead)
	collect := auth.Require(auth.PermBillingCollect)
	prop.GET("/folios", read, h(m.listFolios))
	prop.GET("/folios/:folioId", read, h(m.getFolio))
	prop.GET("/reservations/:reservationId/folio", read, h(m.getReservationFolio))
	prop.POST("/folios/:folioId/charges", collect, h(m.postCharge))
	prop.POST("/folios/:folioId/payments", collect, h(m.recordPayment))
	prop.POST("/folios/:folioId/invoices", collect, h(m.issueInvoice))
	prop.POST("/payments/:paymentId/refunds", auth.Require(auth.PermBillingRefund), h(m.recordRefund))
	prop.GET("/payment-operations/:operationId", read, h(m.getOperation))
	prop.GET("/invoices", read, h(m.listInvoices))
	prop.GET("/invoices/:invoiceId", read, h(m.getInvoice))
	prop.GET("/receipts/:receiptId", read, h(m.getReceipt))
}

// PublicRoutes registers the unauthenticated payment status endpoint used by customer checkout.
func (m *Module) PublicRoutes(public *gin.RouterGroup) {
	public.GET("/public/payment-operations/:operationId", httpx.Handle(m.getPublicOperation))
}
