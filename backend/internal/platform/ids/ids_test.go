package ids

import (
	"regexp"
	"testing"
)

func TestBookingReferenceFormatAndEntropy(t *testing.T) {
	re := regexp.MustCompile(`^HB-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)
	seen := map[string]bool{}
	for i := 0; i < 5000; i++ {
		r := BookingReference()
		if !re.MatchString(r) {
			t.Fatalf("bad reference %q", r)
		}
		if seen[r] {
			t.Fatalf("collision %q", r)
		}
		seen[r] = true
	}
	if NormalizeBookingReference(" hb-0o1i-l234-abcd ") != "HB-0011-1234-ABCD" {
		t.Fatalf("normalisation: %q", NormalizeBookingReference(" hb-0o1i-l234-abcd "))
	}
}

func TestTokensAreHashedAndUnique(t *testing.T) {
	a, ha := Token()
	b, _ := Token()
	if a == b || len(a) < 40 || string(HashToken(a)) != string(ha) {
		t.Fatal("token generation")
	}
	if New().Version() != 7 {
		t.Fatal("expected UUIDv7")
	}
}
