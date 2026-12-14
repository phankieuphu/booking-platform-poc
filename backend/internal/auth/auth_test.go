package auth

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestPropertyAccessDecisions(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	assigned := &Principal{Permissions: map[string]bool{PermReservationsRead: true}, PropertyIDs: map[uuid.UUID]bool{a: true}}
	if !assigned.CanAccessProperty(a) || assigned.CanAccessProperty(b) {
		t.Fatal("assigned staff must reach only assigned properties")
	}
	owner := &Principal{Permissions: map[string]bool{PermPropertiesAll: true}, PropertyIDs: map[uuid.UUID]bool{}}
	if !owner.CanAccessProperty(b) {
		t.Fatal("properties.all grants tenant-wide access")
	}
	var nobody *Principal
	if nobody.Can(PermReservationsRead) || nobody.CanAccessProperty(a) {
		t.Fatal("nil principal has no access")
	}
}

func TestSystemRolesUseKnownPermissionsAndAreDistinct(t *testing.T) {
	for _, r := range SystemRoles() {
		for _, p := range r.Permissions {
			if !slices.Contains(AllPermissions, p) {
				t.Errorf("role %s uses unknown permission %s", r.Name, p)
			}
		}
	}
	roles := map[string][]string{}
	for _, r := range SystemRoles() {
		roles[r.Name] = r.Permissions
	}
	if slices.Contains(roles["Housekeeping"], PermBillingRead) || slices.Contains(roles["Receptionist"], PermBillingRefund) {
		t.Fatal("least privilege: housekeeping has no billing, receptionists cannot refund")
	}
	if slices.Contains(roles["Manager"], PermPropertiesAll) || slices.Contains(roles["Manager"], PermStaffWrite) {
		t.Fatal("managers administer assigned properties only")
	}
	if !CheckPassword(mustHash(t, "correct-horse"), "correct-horse") || CheckPassword(mustHash(t, "x-y-z-12345"), "nope") || CheckPassword("", "x") {
		t.Fatal("password checks")
	}
}

func mustHash(t *testing.T, pw string) string {
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
