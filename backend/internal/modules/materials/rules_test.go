package materials

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/google/uuid"
)

func TestParseQuantity(t *testing.T) {
	cases := []struct {
		in     string
		places int
		want   string
		ok     bool
	}{
		{"3", 0, "3", true},
		{"2.500", 1, "2.5", true}, // trailing zeros do not count toward scale
		{"2.55", 1, "", false},
		{"0.000001", 6, "0.000001", true},
		{"-4", 0, "-4", true},
		{"1e3", 0, "", false}, // exponents rejected
		{"1.5", 0, "", false},
		{"abc", 2, "", false},
		{"123456789012345", 0, "", false}, // 15 integer digits
	}
	for _, c := range cases {
		r, err := ParseQuantity(json.Number(c.in), c.places)
		if (err == nil) != c.ok {
			t.Fatalf("%s/%d: ok=%v err=%v", c.in, c.places, c.ok, err)
		}
		if c.ok && FormatQuantity(r) != c.want {
			t.Fatalf("%s: got %s want %s", c.in, FormatQuantity(r), c.want)
		}
	}
}

func TestTrimDecimal(t *testing.T) {
	for in, want := range map[string]string{"12.500000": "12.5", "3.000000": "3", "0.000000": "0", "10": "10", "-0.000000": "0"} {
		if got := TrimDecimal(in); got != want {
			t.Fatalf("TrimDecimal(%q) = %q, want %q", in, got, want)
		}
	}
}

func rat(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }

func TestPlanMovement(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	ok := []struct {
		name string
		spec MovementSpec
		legs []Leg
		abs  string
	}{
		{"receipt", MovementSpec{Type: TypeReceipt, Qty: rat("5"), To: &a}, []Leg{{a, 1, "receipt"}}, "5"},
		{"consumption", MovementSpec{Type: TypeConsumption, Qty: rat("2"), From: &a}, []Leg{{a, -1, "consumption"}}, "2"},
		{"transfer", MovementSpec{Type: TypeTransfer, Qty: rat("3"), From: &a, To: &b}, []Leg{{a, -1, "transfer_out"}, {b, 1, "transfer_in"}}, "3"},
		{"adjust in uses to", MovementSpec{Type: TypeAdjustment, Qty: rat("1"), To: &b, Reason: "count"}, []Leg{{b, 1, "adjustment_in"}}, "1"},
		{"adjust in falls back to from", MovementSpec{Type: TypeAdjustment, Qty: rat("1"), From: &a, Reason: "count"}, []Leg{{a, 1, "adjustment_in"}}, "1"},
		{"adjust out", MovementSpec{Type: TypeAdjustment, Qty: rat("-2"), From: &a, Reason: "count"}, []Leg{{a, -1, "adjustment_out"}}, "2"},
		{"waste", MovementSpec{Type: TypeWaste, Qty: rat("1"), From: &a, Reason: "spoiled"}, []Leg{{a, -1, "waste"}}, "1"},
	}
	for _, c := range ok {
		legs, abs, err := PlanMovement(c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if FormatQuantity(abs) != c.abs || len(legs) != len(c.legs) {
			t.Fatalf("%s: got %v %s", c.name, legs, FormatQuantity(abs))
		}
		for i := range legs {
			if legs[i] != c.legs[i] {
				t.Fatalf("%s: leg %d = %v, want %v", c.name, i, legs[i], c.legs[i])
			}
		}
	}
	bad := []MovementSpec{
		{Type: TypeReceipt, Qty: rat("5")},                         // missing to
		{Type: TypeReceipt, Qty: rat("-5"), To: &a},                // negative receipt
		{Type: TypeConsumption, Qty: rat("0"), From: &a},           // zero
		{Type: TypeTransfer, Qty: rat("1"), From: &a, To: &a},      // same location
		{Type: TypeAdjustment, Qty: rat("1"), To: &a},              // no reason
		{Type: TypeAdjustment, Qty: rat("0"), To: &a, Reason: "x"}, // zero adjustment
		{Type: TypeWaste, Qty: rat("1"), From: &a},                 // no reason
		{Type: "teleport", Qty: rat("1"), From: &a},
	}
	for i, s := range bad {
		if _, _, err := PlanMovement(s); err == nil {
			t.Fatalf("bad case %d accepted", i)
		}
	}
}

func TestContractTypeMapping(t *testing.T) {
	if ContractType("transfer_in") != TypeTransfer || ContractType("adjustment_out") != TypeAdjustment || ContractType("receipt") != TypeReceipt {
		t.Fatal("contract type mapping")
	}
	if got := DBTypes(TypeAdjustment); len(got) != 2 {
		t.Fatalf("DBTypes(adjustment) = %v", got)
	}
	if DBTypes("") != nil || DBTypes(TypeTransfer)[0] != "transfer_out" {
		t.Fatal("DBTypes mapping")
	}
}

func TestCrossesBelow(t *testing.T) {
	cases := []struct {
		before, after, thr string
		want               bool
	}{
		{"10", "4", "5", true},
		{"5", "4", "5", true},   // at threshold counts as not low
		{"4", "3", "5", false},  // already low
		{"10", "6", "5", false}, // still above
		{"10", "0", "0", false}, // zero threshold never alerts
		{"3", "8", "5", false},  // replenishment
	}
	for _, c := range cases {
		if got := CrossesBelow(rat(c.before), rat(c.after), rat(c.thr)); got != c.want {
			t.Fatalf("%+v: got %v", c, got)
		}
	}
}

func TestNormalizeUnitCode(t *testing.T) {
	if c, ok := NormalizeUnitCode(" Toilet Rolls "); !ok || c != "toilet_rolls" {
		t.Fatalf("got %q %v", c, ok)
	}
	if _, ok := NormalizeUnitCode("1kg"); ok {
		t.Fatal("unit codes must start with a letter")
	}
}
