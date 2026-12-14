package billing

import (
	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Portal folio entry kinds.
const (
	KindRoomCharge    = "room_charge"
	KindRoomDiscount  = "room_discount"
	KindRoomCredit    = "room_credit"
	KindFee           = "fee"
	KindTax           = "tax"
	KindServiceCharge = "service_charge"
)

// EntryKind maps a stored charge or credit to the portal's entry kind.
func EntryKind(entryType, category string, creditKind *string) string {
	switch category {
	case CatRoom:
		if entryType == EntryCredit {
			if creditKind != nil && *creditKind == "discount" {
				return KindRoomDiscount
			}
			return KindRoomCredit
		}
		return KindRoomCharge
	case CatFee:
		return KindFee
	case CatTax:
		return KindTax
	default:
		return KindServiceCharge
	}
}

// SignedAmount returns the amount as shown to clients: credits are negative.
func SignedAmount(entryType string, amount int64) int64 {
	if entryType == EntryCredit {
		return -amount
	}
	return amount
}

// ChargeCategory maps a postable charge kind to its stored category. ok is false for credit kinds.
func ChargeCategory(kind string) (category string, ok bool) {
	switch kind {
	case KindRoomCharge:
		return CatRoom, true
	case KindFee:
		return CatFee, true
	case KindTax:
		return CatTax, true
	case KindServiceCharge:
		return CatOther, true
	}
	return "", false
}

// CreditKindFor maps a credit entry kind to the stored credit_kind.
func CreditKindFor(kind string) (string, bool) {
	switch kind {
	case KindRoomDiscount:
		return "discount", true
	case KindRoomCredit:
		return "adjustment", true
	}
	return "", false
}

// FolioStatus derives the portal folio status: "settled" once posted charges are fully paid.
func FolioStatus(stored string, t Totals) string {
	if stored == "open" && t.Due() > 0 && t.Balance == 0 {
		return "settled"
	}
	return stored
}

// PaymentRecordStatus derives the portal payment status from the operation and its refunds.
func PaymentRecordStatus(opStatus string, amount, refunded int64) string {
	switch opStatus {
	case "pending":
		return "pending"
	case "failed":
		return "failed"
	}
	switch {
	case refunded >= amount && amount > 0:
		return "refunded"
	case refunded > 0:
		return "partially_refunded"
	default:
		return "captured"
	}
}

// OpenCharge is a charge with an uncredited remainder.
type OpenCharge struct {
	ID        uuid.UUID
	Remaining int64
}

// CreditPart is the portion of a credit applied to one charge.
type CreditPart struct {
	ChargeID uuid.UUID
	Amount   int64
}

// AllocateCredit spreads a credit across open charges in the given order (business date order),
// never exceeding any charge's remainder. It fails when the charges cannot absorb the amount.
func AllocateCredit(charges []OpenCharge, amount int64) ([]CreditPart, error) {
	var out []CreditPart
	left := amount
	for _, c := range charges {
		if left == 0 {
			break
		}
		if c.Remaining <= 0 {
			continue
		}
		take := min(c.Remaining, left)
		out = append(out, CreditPart{ChargeID: c.ID, Amount: take})
		left -= take
	}
	if left > 0 {
		return nil, httpx.Conflict(httpx.CodeCreditExceeds, "the credit exceeds the uncredited remainder of the charges").
			With("creditableMinor", amount-left)
	}
	return out, nil
}
