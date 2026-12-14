package booking

import (
	"errors"
	"testing"
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

func code(err error) string {
	var e *httpx.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestStayTransitions(t *testing.T) {
	arr, dep := d("2026-03-10"), d("2026-03-13")
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"cancel confirmed", CheckCancel(StatusConfirmed), ""},
		{"cancel in-house", CheckCancel(StatusCheckedIn), httpx.CodeInvalidTransition},
		{"check-in before arrival", CheckCheckIn(StatusConfirmed, arr, dep, d("2026-03-09")), httpx.CodeBusinessDate},
		{"check-in on arrival", CheckCheckIn(StatusConfirmed, arr, dep, arr), ""},
		{"late check-in during stay", CheckCheckIn(StatusConfirmed, arr, dep, d("2026-03-12")), ""},
		{"check-in on departure day", CheckCheckIn(StatusConfirmed, arr, dep, dep), httpx.CodeBusinessDate},
		{"check-in twice", CheckCheckIn(StatusCheckedIn, arr, dep, arr), httpx.CodeInvalidTransition},
		{"check-in cancelled", CheckCheckIn(StatusCancelled, arr, dep, arr), httpx.CodeInvalidTransition},
		{"check-out in-house", CheckCheckOut(StatusCheckedIn), ""},
		{"check-out confirmed", CheckCheckOut(StatusConfirmed), httpx.CodeInvalidTransition},
		{"transfer in-house", CheckTransfer(StatusCheckedIn, dep, d("2026-03-11")), ""},
		{"transfer after stay", CheckTransfer(StatusCheckedIn, dep, dep), httpx.CodeBusinessDate},
		{"transfer checked-out", CheckTransfer(StatusCheckedOut, dep, arr), httpx.CodeInvalidTransition},
		{"date change upcoming", CheckDateChange(StatusConfirmed, arr, d("2026-03-11"), d("2026-03-14"), d("2026-03-01")), ""},
		{"date change into past", CheckDateChange(StatusConfirmed, arr, d("2026-02-28"), dep, d("2026-03-01")), httpx.CodeBusinessDate},
		{"in-house extend", CheckDateChange(StatusCheckedIn, arr, arr, d("2026-03-15"), d("2026-03-11")), ""},
		{"in-house cannot move arrival", CheckDateChange(StatusCheckedIn, arr, d("2026-03-11"), dep, d("2026-03-11")), httpx.CodeBusinessDate},
		{"in-house cannot end today", CheckDateChange(StatusCheckedIn, arr, arr, d("2026-03-11"), d("2026-03-11")), httpx.CodeBusinessDate},
		{"no date change after checkout", CheckDateChange(StatusCheckedOut, arr, arr, dep, arr), httpx.CodeInvalidTransition},
	}
	for _, tc := range cases {
		if got := code(tc.err); got != tc.want {
			t.Errorf("%s: got %q want %q (%v)", tc.name, got, tc.want, tc.err)
		}
	}
}

func TestNoShowCutoffUsesPropertyLocalTime(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	ny, _ := time.LoadLocation("America/New_York")
	arrival := d("2026-03-10")
	cutoff := 23 * time.Hour
	// 2026-03-10 23:00 in Tokyo is 14:00 UTC.
	if err := CheckNoShow(StatusConfirmed, arrival, time.Date(2026, 3, 10, 13, 59, 0, 0, time.UTC), tokyo, cutoff); code(err) != httpx.CodeBusinessDate {
		t.Fatalf("before Tokyo cutoff should be refused: %v", err)
	}
	if err := CheckNoShow(StatusConfirmed, arrival, time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC), tokyo, cutoff); err != nil {
		t.Fatalf("at Tokyo cutoff should be allowed: %v", err)
	}
	// The same instant is still mid-morning in New York (EDT, UTC-4 after 2026-03-08).
	if err := CheckNoShow(StatusConfirmed, arrival, time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC), ny, cutoff); code(err) != httpx.CodeBusinessDate {
		t.Fatalf("before New York cutoff should be refused: %v", err)
	}
	if err := CheckNoShow(StatusConfirmed, arrival, time.Date(2026, 3, 11, 3, 0, 0, 0, time.UTC), ny, cutoff); err != nil {
		t.Fatalf("after New York cutoff should be allowed: %v", err)
	}
	if err := CheckNoShow(StatusCheckedIn, arrival, time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC), ny, cutoff); code(err) != httpx.CodeInvalidTransition {
		t.Fatalf("checked-in guest cannot be a no-show: %v", err)
	}
}
