package dates

import (
	"testing"
	"time"
)

func TestBusinessDateAcrossTimeZones(t *testing.T) {
	instant := time.Date(2026, 3, 2, 23, 30, 0, 0, time.UTC)
	for tz, want := range map[string]string{"UTC": "2026-03-02", "Asia/Tokyo": "2026-03-03", "America/Los_Angeles": "2026-03-02", "Pacific/Kiritimati": "2026-03-03"} {
		loc, _ := time.LoadLocation(tz)
		if got := Format(BusinessDate(instant, loc)); got != want {
			t.Errorf("%s: got %s want %s", tz, got, want)
		}
	}
}

func TestNightsAreHalfOpen(t *testing.T) {
	n := Nights(MustParse("2026-03-30"), MustParse("2026-04-02"))
	if len(n) != 3 || Format(n[0]) != "2026-03-30" || Format(n[2]) != "2026-04-01" {
		t.Fatalf("unexpected nights %v", n)
	}
	if NightCount(MustParse("2026-03-07"), MustParse("2026-03-09")) != 2 { // spans the US DST switch
		t.Fatal("night count must ignore DST")
	}
}

func TestLocalInstantHandlesDST(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	got := LocalInstant(MustParse("2026-03-08"), 23*time.Hour, ny) // EDT starts that morning
	if !got.Equal(time.Date(2026, 3, 9, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("got %s", got)
	}
}

func TestValidateStay(t *testing.T) {
	if ValidateStay(MustParse("2026-03-02"), MustParse("2026-03-02"), 30) == nil {
		t.Fatal("zero-night stay must fail")
	}
	if ValidateStay(MustParse("2026-03-02"), MustParse("2026-04-02"), 30) == nil {
		t.Fatal("31-night stay must fail")
	}
	if err := ValidateStay(MustParse("2026-03-02"), MustParse("2026-04-01"), 30); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseClock("25:00"); err == nil {
		t.Fatal("invalid clock accepted")
	}
}
