// Package dates handles property-local business dates and half-open stay ranges.
package dates

import (
	"fmt"
	"time"
)

// Layout is the wire format for business dates.
const Layout = time.DateOnly

// Parse parses YYYY-MM-DD as a UTC-midnight civil date.
func Parse(s string) (time.Time, error) { return time.Parse(Layout, s) }

// MustParse parses or panics; for literals in tests and seeds.
func MustParse(s string) time.Time {
	t, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return t
}

// Format renders a civil date.
func Format(t time.Time) string { return t.Format(Layout) }

// Nights returns each night in the half-open stay [arrival, departure).
func Nights(arrival, departure time.Time) []time.Time {
	var out []time.Time
	for d := arrival; d.Before(departure); d = d.AddDate(0, 0, 1) {
		out = append(out, d)
	}
	return out
}

// NightCount returns the number of nights in [arrival, departure).
func NightCount(arrival, departure time.Time) int {
	return int(departure.Sub(arrival).Hours()/24 + 0.5)
}

// BusinessDate returns the civil date at instant now in the property's time zone.
func BusinessDate(now time.Time, loc *time.Location) time.Time {
	l := now.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

// LocalInstant returns the UTC instant of a wall-clock time on a civil date in loc. The wall
// clock is built field by field (not midnight plus elapsed time) so DST transitions are honoured.
func LocalInstant(date time.Time, clock time.Duration, loc *time.Location) time.Time {
	h, m, s := int(clock/time.Hour), int(clock%time.Hour/time.Minute), int(clock%time.Minute/time.Second)
	return time.Date(date.Year(), date.Month(), date.Day(), h, m, s, 0, loc).UTC()
}

// ParseClock parses HH:MM or HH:MM:SS into a duration since midnight.
func ParseClock(s string) (time.Duration, error) {
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second, nil
		}
	}
	return 0, fmt.Errorf("invalid clock time %q", s)
}

// ValidateStay checks a stay's dates; maxNights bounds the request size.
func ValidateStay(arrival, departure time.Time, maxNights int) error {
	if !departure.After(arrival) {
		return fmt.Errorf("departure must be after arrival")
	}
	if n := NightCount(arrival, departure); n > maxNights {
		return fmt.Errorf("stays are limited to %d nights", maxNights)
	}
	return nil
}
