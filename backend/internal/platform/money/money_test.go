package money

import "testing"

func TestApplyBpsRoundsHalfAwayFromZero(t *testing.T) {
	cases := []struct{ amount, bps, want int64 }{
		{10000, 1250, 1250}, {9999, 1250, 1250}, {1, 5000, 1}, {3, 5000, 2}, {-3, 5000, -2}, {10000, -2500, -2500}, {0, 9999, 0},
	}
	for _, c := range cases {
		if got := ApplyBps(c.amount, c.bps); got != c.want {
			t.Errorf("ApplyBps(%d, %d) = %d, want %d", c.amount, c.bps, got, c.want)
		}
	}
}

func TestAllocateSumsExactly(t *testing.T) {
	parts := Allocate(1001, 3)
	if parts[0]+parts[1]+parts[2] != 1001 || parts[0] != 334 || parts[2] != 333 {
		t.Fatalf("unexpected parts %v", parts)
	}
	if Allocate(5, 0) != nil {
		t.Fatal("zero parts")
	}
}
