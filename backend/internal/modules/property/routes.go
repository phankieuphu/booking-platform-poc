package property

import (
	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Routes registers property endpoints. staff is authenticated; prop is staff + PropertyScope.
func (m *Module) Routes(staff, prop *gin.RouterGroup) {
	h := httpx.Handle
	manage := auth.Require(auth.PermRoomsWrite)
	read := auth.Require(auth.PermReservationsRead)
	rooms := auth.Require(auth.PermRoomsRead)

	staff.GET("/properties", h(m.listProperties))
	staff.POST("/properties", auth.Require(auth.PermPropertyWrite), h(m.createProperty))
	prop.GET("", h(m.getPropertyH))
	prop.PATCH("", auth.Require(auth.PermPropertyWrite), h(m.patchProperty))

	prop.GET("/buildings", rooms, h(m.listBuildings))
	prop.POST("/buildings", manage, h(m.createBuilding))
	prop.PATCH("/buildings/:buildingId", manage, h(m.patchBuilding))
	prop.DELETE("/buildings/:buildingId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "buildings", "buildingId", "building") }))

	prop.GET("/floors", rooms, h(m.listFloors))
	prop.POST("/floors", manage, h(m.createFloor))
	prop.PATCH("/floors/:floorId", manage, h(m.patchFloor))
	prop.DELETE("/floors/:floorId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "floors", "floorId", "floor") }))

	prop.GET("/room-types", rooms, h(m.listRoomTypes))
	prop.POST("/room-types", manage, h(m.createRoomType))
	prop.PATCH("/room-types/:roomTypeId", manage, h(m.patchRoomType))
	prop.DELETE("/room-types/:roomTypeId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "room_types", "roomTypeId", "room type") }))

	prop.GET("/rooms", rooms, h(m.listRooms))
	prop.POST("/rooms", manage, h(m.createRoom))
	prop.PATCH("/rooms/:roomId", manage, h(m.patchRoom))
	prop.DELETE("/rooms/:roomId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "rooms", "roomId", "room") }))
	prop.POST("/rooms/:roomId/status", auth.Require(auth.PermRoomsStatusWrite), h(m.setRoomStatus))
	prop.GET("/rooms/:roomId/history", rooms, h(m.roomHistory))

	prop.GET("/rate-plans", rooms, h(m.listRatePlans))
	prop.POST("/rate-plans", manage, h(m.createRatePlan))
	prop.PATCH("/rate-plans/:ratePlanId", manage, h(m.patchRatePlan))
	prop.DELETE("/rate-plans/:ratePlanId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "rate_plans", "ratePlanId", "rate plan") }))

	prop.GET("/seasonal-rules", rooms, h(m.listSeasonalRules))
	prop.POST("/seasonal-rules", manage, h(m.createSeasonalRule))
	prop.PATCH("/seasonal-rules/:ruleId", manage, h(m.patchSeasonalRule))
	prop.DELETE("/seasonal-rules/:ruleId", manage, h(func(c *gin.Context) error { return m.deleteRow(c, "seasonal_rules", "ruleId", "seasonal rule") }))

	prop.GET("/calendar", read, h(m.calendar))
	prop.GET("/room-blocks", rooms, h(m.listBlocks))
	prop.POST("/room-blocks", auth.Require(auth.PermRoomsStatusWrite), h(m.createBlock))
	prop.POST("/room-blocks/:blockId/cancel", auth.Require(auth.PermRoomsStatusWrite), h(m.cancelBlock))
}
