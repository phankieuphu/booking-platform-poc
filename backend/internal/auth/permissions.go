package auth

// Permission codes. Authorization checks these codes, never role names. The codes match the
// portal contract (web/src/lib/api/permissions.ts) plus a few finer-grained backend codes.
const (
	PermTenantSettingsRead  = "tenant.settings.read"
	PermTenantSettingsWrite = "tenant.settings.write"
	PermStaffRead           = "staff.read"
	PermStaffWrite          = "staff.write"
	PermPropertiesAll       = "properties.all"
	PermPropertyWrite       = "property.write"
	PermRoomsRead           = "rooms.read"
	PermRoomsWrite          = "rooms.write"
	PermRoomsStatusWrite    = "rooms.status.write"
	PermReservationsRead    = "reservations.read"
	PermReservationsWrite   = "reservations.write"
	PermReservationsCheckin = "reservations.checkin"
	PermDiscountsApply      = "discounts.apply"
	PermGuestsRead          = "guests.read"
	PermGuestsWrite         = "guests.write"
	PermInventoryRead       = "inventory.read"
	PermInventoryWrite      = "inventory.write"
	PermBillingRead         = "billing.read"
	PermBillingCollect      = "billing.collect"
	PermBillingRefund       = "billing.refund"
	PermReportsRead         = "reports.read"
	PermReportsFinancial    = "reports.financial"
	PermAuditRead           = "audit.read"

	// PermPlatformAdmin is reported for platform-administrator sessions; it is not grantable to roles.
	PermPlatformAdmin = "platform.admin"
)

// AllPermissions lists every grantable code (mirrors the permissions table).
var AllPermissions = []string{
	PermTenantSettingsRead, PermTenantSettingsWrite, PermStaffRead, PermStaffWrite, PermPropertiesAll,
	PermPropertyWrite, PermRoomsRead, PermRoomsWrite, PermRoomsStatusWrite, PermReservationsRead,
	PermReservationsWrite, PermReservationsCheckin, PermDiscountsApply, PermGuestsRead, PermGuestsWrite,
	PermInventoryRead, PermInventoryWrite, PermBillingRead, PermBillingCollect, PermBillingRefund,
	PermReportsRead, PermReportsFinancial, PermAuditRead,
}

// SystemRole is a default role template created for every new tenant. Tenants may edit them or
// add their own roles; the names are labels only.
type SystemRole struct {
	Name        string
	Description string
	Permissions []string
}

// SystemRoles returns the provisional POC role templates.
func SystemRoles() []SystemRole {
	return []SystemRole{
		{"Owner", "Administers the whole tenant", AllPermissions},
		{"Manager", "Administers assigned properties", []string{
			PermTenantSettingsRead, PermStaffRead, PermPropertyWrite, PermRoomsRead, PermRoomsWrite, PermRoomsStatusWrite,
			PermReservationsRead, PermReservationsWrite, PermReservationsCheckin, PermDiscountsApply, PermGuestsRead,
			PermGuestsWrite, PermInventoryRead, PermInventoryWrite, PermBillingRead, PermBillingCollect, PermBillingRefund,
			PermReportsRead, PermReportsFinancial, PermAuditRead}},
		{"Receptionist", "Handles guests, bookings, stays, and permitted collections", []string{
			PermRoomsRead, PermRoomsStatusWrite, PermReservationsRead, PermReservationsWrite, PermReservationsCheckin,
			PermGuestsRead, PermGuestsWrite, PermBillingRead, PermBillingCollect, PermInventoryRead, PermReportsRead}},
		{"Housekeeping", "Updates operational room status and records material use", []string{
			PermRoomsRead, PermRoomsStatusWrite, PermReservationsRead, PermInventoryRead, PermInventoryWrite}},
		{"Accountant", "Handles billing, refunds, and financial reports", []string{
			PermReservationsRead, PermGuestsRead, PermBillingRead, PermBillingCollect, PermBillingRefund,
			PermReportsRead, PermReportsFinancial}},
	}
}
