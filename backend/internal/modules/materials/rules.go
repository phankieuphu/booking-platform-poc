package materials

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Quantities are exact decimals. JSON numbers are decoded as json.Number (never float64), parsed
// into big.Rat, and must not carry more fractional digits than the material's decimal_places.

var quantityRe = regexp.MustCompile(`^-?\d{1,14}(\.\d{1,6})?$`)

// ParseQuantity parses a JSON number exactly and enforces the material's scale. Exponents are
// rejected. Trailing fractional zeros do not count toward the scale ("2.500" has scale 1).
func ParseQuantity(n json.Number, decimalPlaces int) (*big.Rat, error) {
	s := strings.TrimSpace(n.String())
	if !quantityRe.MatchString(s) {
		return nil, fmt.Errorf("must be a decimal number with at most 14 integer and 6 fractional digits")
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		frac := strings.TrimRight(s[i+1:], "0")
		if len(frac) > decimalPlaces {
			return nil, fmt.Errorf("must have at most %d decimal places for this material", decimalPlaces)
		}
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("is not a valid number")
	}
	return r, nil
}

// FormatQuantity renders an exact quantity as a plain decimal string without trailing zeros.
func FormatQuantity(r *big.Rat) string {
	return TrimDecimal(r.FloatString(6))
}

// TrimDecimal strips trailing fractional zeros ("12.500000" -> "12.5", "3.000000" -> "3").
func TrimDecimal(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// Contract movement types accepted by the API.
const (
	TypeReceipt     = "receipt"
	TypeConsumption = "consumption"
	TypeTransfer    = "transfer"
	TypeAdjustment  = "adjustment"
	TypeWaste       = "waste"
)

// Leg is one ledger row produced by a movement request.
type Leg struct {
	LocationID uuid.UUID
	Direction  int    // +1 inflow, -1 outflow
	DBType     string // stock_movements.movement_type
}

// MovementSpec is the validated shape of a movement request.
type MovementSpec struct {
	Type   string
	Qty    *big.Rat // signed for adjustments, positive otherwise
	From   *uuid.UUID
	To     *uuid.UUID
	Reason string
}

// PlanMovement maps a movement request to ledger legs and the absolute quantity moved.
func PlanMovement(s MovementSpec) ([]Leg, *big.Rat, error) {
	sign := s.Qty.Sign()
	abs := new(big.Rat).Abs(s.Qty)
	positive := func() error {
		if sign <= 0 {
			return httpx.Invalid(httpx.Field("quantity", "range", "must be greater than zero"))
		}
		return nil
	}
	need := func(loc *uuid.UUID, field string) error {
		if loc == nil {
			return httpx.Invalid(httpx.Field(field, "required", "is required for "+s.Type+" movements"))
		}
		return nil
	}
	switch s.Type {
	case TypeReceipt:
		if err := firstErr(positive(), need(s.To, "toLocationId")); err != nil {
			return nil, nil, err
		}
		return []Leg{{*s.To, 1, "receipt"}}, abs, nil
	case TypeConsumption:
		if err := firstErr(positive(), need(s.From, "fromLocationId")); err != nil {
			return nil, nil, err
		}
		return []Leg{{*s.From, -1, "consumption"}}, abs, nil
	case TypeWaste:
		if err := firstErr(positive(), need(s.From, "fromLocationId")); err != nil {
			return nil, nil, err
		}
		if strings.TrimSpace(s.Reason) == "" {
			return nil, nil, httpx.Invalid(httpx.Field("reason", "required", "is required for waste"))
		}
		return []Leg{{*s.From, -1, "waste"}}, abs, nil
	case TypeTransfer:
		if err := firstErr(positive(), need(s.From, "fromLocationId"), need(s.To, "toLocationId")); err != nil {
			return nil, nil, err
		}
		if *s.From == *s.To {
			return nil, nil, httpx.Invalid(httpx.Field("toLocationId", "same_location", "must differ from fromLocationId"))
		}
		return []Leg{{*s.From, -1, "transfer_out"}, {*s.To, 1, "transfer_in"}}, abs, nil
	case TypeAdjustment:
		if sign == 0 {
			return nil, nil, httpx.Invalid(httpx.Field("quantity", "range", "must not be zero"))
		}
		if strings.TrimSpace(s.Reason) == "" {
			return nil, nil, httpx.Invalid(httpx.Field("reason", "required", "is required for adjustments"))
		}
		if sign > 0 {
			loc := s.To
			if loc == nil {
				loc = s.From
			}
			if err := need(loc, "toLocationId"); err != nil {
				return nil, nil, err
			}
			return []Leg{{*loc, 1, "adjustment_in"}}, abs, nil
		}
		loc := s.From
		if loc == nil {
			loc = s.To
		}
		if err := need(loc, "fromLocationId"); err != nil {
			return nil, nil, err
		}
		return []Leg{{*loc, -1, "adjustment_out"}}, abs, nil
	}
	return nil, nil, httpx.Invalid(httpx.Field("movementType", "oneof", "must be one of: receipt consumption transfer adjustment waste"))
}

// ContractType maps a ledger row type back to the contract movement type.
func ContractType(dbType string) string {
	switch dbType {
	case "transfer_out", "transfer_in":
		return TypeTransfer
	case "adjustment_in", "adjustment_out":
		return TypeAdjustment
	}
	return dbType
}

// DBTypes maps a contract movement type filter to ledger row types.
func DBTypes(contract string) []string {
	switch contract {
	case TypeTransfer:
		return []string{"transfer_out"}
	case TypeAdjustment:
		return []string{"adjustment_in", "adjustment_out"}
	case "":
		return nil
	}
	return []string{contract}
}

// CrossesBelow reports whether a movement takes the property total from at-or-above the
// threshold to below it. A zero threshold never alerts.
func CrossesBelow(before, after, threshold *big.Rat) bool {
	return threshold.Sign() > 0 && before.Cmp(threshold) >= 0 && after.Cmp(threshold) < 0
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// NormalizeUnitCode turns a display unit ("Rolls", "kg") into a unit code ("rolls", "kg").
func NormalizeUnitCode(s string) (string, bool) {
	c := strings.ToLower(strings.TrimSpace(s))
	c = strings.Join(strings.FieldsFunc(c, func(r rune) bool { return r == ' ' || r == '-' }), "_")
	return c, unitRe.MatchString(c)
}

var unitRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,15}$`)
