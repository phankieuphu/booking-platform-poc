package booking

import (
	"time"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Reservation statuses.
const (
	StatusConfirmed  = "confirmed"
	StatusCheckedIn  = "checked_in"
	StatusCheckedOut = "checked_out"
	StatusCancelled  = "cancelled"
	StatusNoShow     = "no_show"
)

func transitionErr(from, action string) error {
	return httpx.Conflict(httpx.CodeInvalidTransition, "cannot "+action+" a reservation that is "+from).
		With("currentStatus", from)
}

func dateErr(detail string) error { return httpx.Conflict(httpx.CodeBusinessDate, detail) }

// CheckCancel allows cancelling a reservation that has not started.
func CheckCancel(status string) error {
	if status != StatusConfirmed {
		return transitionErr(status, "cancel")
	}
	return nil
}

// CheckCheckIn allows check-in from the arrival date until the night before departure.
func CheckCheckIn(status string, arrival, departure, today time.Time) error {
	if status != StatusConfirmed {
		return transitionErr(status, "check in")
	}
	if today.Before(arrival) {
		return dateErr("check-in opens on the arrival date " + dates.Format(arrival))
	}
	if !today.Before(departure) {
		return dateErr("the stay has already ended")
	}
	return nil
}

// CheckCheckOut allows check-out of an in-house reservation.
func CheckCheckOut(status string) error {
	if status != StatusCheckedIn {
		return transitionErr(status, "check out")
	}
	return nil
}

// CheckNoShow allows marking a no-show once the property-local cutoff on the arrival date passes.
func CheckNoShow(status string, arrival time.Time, now time.Time, loc *time.Location, cutoff time.Duration) error {
	if status != StatusConfirmed {
		return transitionErr(status, "mark as no-show")
	}
	if at := dates.LocalInstant(arrival, cutoff, loc); now.Before(at) {
		return dateErr("no-show can be recorded after " + at.In(loc).Format("2006-01-02 15:04 MST"))
	}
	return nil
}

// CheckTransfer allows moving a room line for upcoming or in-house reservations.
func CheckTransfer(status string, departure, today time.Time) error {
	if status != StatusConfirmed && status != StatusCheckedIn {
		return transitionErr(status, "transfer")
	}
	if !today.Before(departure) {
		return dateErr("the stay has already ended")
	}
	return nil
}

// CheckDateChange validates a stay date change. Upcoming reservations may change both dates;
// in-house reservations may only change the departure, which must stay after today.
func CheckDateChange(status string, oldArrival, newArrival, newDeparture, today time.Time) error {
	switch status {
	case StatusConfirmed:
		if newArrival.Before(today) {
			return dateErr("arrival cannot be in the past")
		}
	case StatusCheckedIn:
		if !newArrival.Equal(oldArrival) {
			return dateErr("arrival cannot change after check-in")
		}
		if !newDeparture.After(today) {
			return dateErr("departure must be after today for an in-house stay")
		}
	default:
		return transitionErr(status, "change the dates of")
	}
	return nil
}
