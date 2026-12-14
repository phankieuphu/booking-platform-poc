package auth

// Permission codes. Authorization checks these codes, never role names.
const (
	PermTenantManage      = "tenant.manage"
	PermStaffManage       = "staff.manage"
	PermRolesManage       = "roles.manage"
	PermPropertiesAll     = "properties.all"
	PermPropertiesCreate  = "properties.create"
	PermPropertyManage    = "property.manage"
	PermRoomsStatus       = "rooms.status"
	PermReservationsRead  = "reservations.read"
	PermReservationsWrite = "reservations.write"
	PermStaysOperate      = "stays.operate"
	PermDiscountsApply    = "discounts.apply"
	PermGuestsRead        = "guests.read"
	PermGuestsWrite       = "guests.write"
	PermInventoryRead     = "inventory.read"
	PermInventoryWrite    = "inventory.write"
	PermInventoryManage   = "inventory.manage"
	PermBillingRead       = "billing.read"
	PermBillingCharge     = "billing.charge"
	PermPaymentsCollect   = "payments.collect"
	PermRefundsIssue      = "refunds.issue"
	PermInvoicesIssue     = "invoices.issue"
	PermReportsRead       = "reports.read"
	PermReportsFinancial  = "reports.financial"
	PermAuditRead         = "audit.read"
)

// AllPermissions lists every code in the catalogue (mirrors the permissions table).
var AllPermissions = []string{
	PermTenantManage, PermStaffManage, PermRolesManage, PermPropertiesAll, PermPropertiesCreate,
	PermPropertyManage, PermRoomsStatus, PermReservationsRead, PermReservationsWrite, PermStaysOperate,
	PermDiscountsApply, PermGuestsRead, PermGuestsWrite, PermInventoryRead, PermInventoryWrite,
	PermInventoryManage, PermBillingRead, PermBillingCharge, PermPaymentsCollect, PermRefundsIssue,
	PermInvoicesIssue, PermReportsRead, PermReportsFinancial, PermAuditRead,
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
			PermPropertyManage, PermRoomsStatus, PermReservationsRead, PermReservationsWrite, PermStaysOperate,
			PermDiscountsApply, PermGuestsRead, PermGuestsWrite, PermInventoryRead, PermInventoryWrite,
			PermInventoryManage, PermBillingRead, PermBillingCharge, PermPaymentsCollect, PermRefundsIssue,
			PermInvoicesIssue, PermReportsRead, PermReportsFinancial, PermAuditRead}},
		{"Receptionist", "Handles guests, bookings, stays, and collections", []string{
			PermReservationsRead, PermReservationsWrite, PermStaysOperate, PermGuestsRead, PermGuestsWrite,
			PermRoomsStatus, PermBillingRead, PermBillingCharge, PermPaymentsCollect, PermInventoryRead,
			PermReportsRead}},
		{"Housekeeping", "Updates operational room status and records material use", []string{
			PermRoomsStatus, PermReservationsRead, PermInventoryRead, PermInventoryWrite}},
		{"Accountant", "Handles billing, refunds, and financial reports", []string{
			PermReservationsRead, PermGuestsRead, PermBillingRead, PermBillingCharge, PermPaymentsCollect,
			PermRefundsIssue, PermInvoicesIssue, PermReportsRead, PermReportsFinancial}},
	}
}
