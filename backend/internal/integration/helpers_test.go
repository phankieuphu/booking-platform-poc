package integration_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// staffBooking creates a staff reservation through the API and returns the response.
func staffBooking(t *testing.T, c *testutil.Client, h *testutil.Hotel, arrival, departure string, lines []map[string]any, extra map[string]any) testutil.Resp {
	t.Helper()
	body := map[string]any{"source": "walk_in", "arrival": arrival, "departure": departure, "adults": len(lines),
		"primaryGuest": map[string]any{"firstName": "Grace", "lastName": "Hopper", "email": "grace@example.com"}, "roomLines": lines}
	for k, v := range extra {
		body[k] = v
	}
	return c.Do("POST", h.Base()+"/reservations", body)
}

func line(roomTypeID string, roomID string) map[string]any {
	l := map[string]any{"roomTypeId": roomTypeID, "quantity": 1}
	if roomID != "" {
		l["roomId"] = roomID
	}
	return l
}

func roleID(t *testing.T, owner *testutil.Client, name string) string {
	t.Helper()
	roles := owner.Do("GET", "/tenant/roles", nil).Must(t, 200)
	for _, r := range testutil.Get(roles.Body, "items").([]any) {
		if r.(map[string]any)["name"] == name {
			return r.(map[string]any)["roleId"].(string)
		}
	}
	t.Fatalf("role %s not found", name)
	return ""
}

// addStaff creates a staff member with the named role assigned to the given properties and logs in.
func addStaff(t *testing.T, e *testutil.Env, owner *testutil.Client, email, role string, propertyIDs ...string) (*testutil.Client, string) {
	t.Helper()
	if propertyIDs == nil {
		propertyIDs = []string{}
	}
	r := owner.Do("POST", "/tenant/staff", map[string]any{"fullName": "Staff " + email, "email": email, "password": "staff-password-1",
		"roleIds": []string{roleID(t, owner, role)}, "assignedPropertyIds": propertyIDs}).Must(t, 201)
	return e.Login(email, "staff-password-1"), r.Str("staffId")
}

func at(e *testutil.Env, rfc string) {
	ts, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		panic(err)
	}
	e.Clock.Set(ts)
}

func assignment(r testutil.Resp, i int) (room, from, to, status string) {
	p := fmt.Sprintf("assignments.%d.", i)
	return r.Str(p + "roomNumber"), r.Str(p + "startDate"), r.Str(p + "endDate"), r.Str(p + "status")
}

func problemCode(r testutil.Resp) string { return r.Str("code") }
