package booking

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Routes registers booking endpoints. public is unauthenticated; prop is staff + PropertyScope.
func (m *Module) Routes(public, prop *gin.RouterGroup) {
	h := httpx.Handle
	public.GET("/public/properties/:slug", h(m.publicProperty))
	public.GET("/public/properties/:slug/availability", h(m.publicAvailability))
	public.POST("/public/properties/:slug/holds", h(m.createHold))
	public.POST("/public/properties/:slug/bookings", h(m.createBooking))
	public.POST("/public/reservation-lookup", h(m.lookup))

	read := auth.Require(auth.PermReservationsRead)
	write := auth.Require(auth.PermReservationsWrite)
	stays := auth.Require(auth.PermReservationsCheckin)
	prop.GET("/availability", read, h(m.staffAvailability))
	prop.GET("/reservations", read, h(m.listReservations))
	prop.POST("/reservations", write, h(m.staffCreate))
	prop.GET("/reservations/:reservationId", read, h(m.getReservation))
	prop.PATCH("/reservations/:reservationId", write, h(m.patchReservation))
	prop.POST("/reservations/:reservationId/change-dates", write, h(m.changeDates))
	prop.POST("/reservations/:reservationId/cancel", write, h(m.cancel))
	prop.POST("/reservations/:reservationId/check-in", stays, h(m.checkIn))
	prop.POST("/reservations/:reservationId/transfer", stays, h(m.transfer))
	prop.POST("/reservations/:reservationId/check-out", stays, h(m.checkOut))
	prop.POST("/reservations/:reservationId/no-show", stays, h(m.noShow))

	prop.GET("/guests", auth.Require(auth.PermGuestsRead), h(m.listGuests))
	prop.POST("/guests", auth.Require(auth.PermGuestsWrite), h(m.createGuest))
	prop.GET("/guests/:guestId", auth.Require(auth.PermGuestsRead), h(m.getGuest))
	prop.PATCH("/guests/:guestId", auth.Require(auth.PermGuestsWrite), h(m.patchGuest))
	prop.PUT("/guests/:guestId/preferences", auth.Require(auth.PermGuestsWrite), h(m.putPreferences))
}
