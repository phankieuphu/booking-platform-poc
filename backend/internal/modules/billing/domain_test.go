package billing

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

func strp(s string) *string { return &s }

func TestEntryKind(t *testing.T) {
	cases := []struct {
		typ, cat string
		ck       *string
		want     string
	}{
		{EntryCharge, CatRoom, nil, KindRoomCharge},
		{EntryCredit, CatRoom, strp("discount"), KindRoomDiscount},
		{EntryCredit, CatRoom, strp("cancellation"), KindRoomCredit},
		{EntryCharge, CatFee, nil, KindFee},
		{EntryCredit, CatFee, strp("adjustment"), KindFee},
		{EntryCharge, CatTax, nil, KindTax},
		{EntryCredit, CatTax, strp("no_show"), KindTax},
		{EntryCharge, CatOther, nil, KindServiceCharge},
	}
	for _, c := range cases {
		if got := EntryKind(c.typ, c.cat, c.ck); got != c.want {
			t.Errorf("EntryKind(%s,%s) = %s, want %s", c.typ, c.cat, got, c.want)
		}
	}
	if SignedAmount(EntryCredit, 500) != -500 || SignedAmount(EntryCharge, 500) != 500 {
		t.Fatal("credits must be negative")
	}
	if _, ok := ChargeCategory(KindRoomDiscount); ok {
		t.Fatal("room_discount is not a charge kind")
	}
	if c, ok := ChargeCategory(KindServiceCharge); !ok || c != CatOther {
		t.Fatal("service_charge maps to other")
	}
}

func TestFolioStatus(t *testing.T) {
	settled := Totals{Charges: 1000, Credits: 200, Payments: 800}
	settled.Balance = settled.Due() - settled.NetPaid()
	if FolioStatus("open", settled) != "settled" {
		t.Fatal("fully paid folio should be settled")
	}
	owing := Totals{Charges: 1000, Payments: 500}
	owing.Balance = owing.Due() - owing.NetPaid()
	if FolioStatus("open", owing) != "open" {
		t.Fatal("folio with balance stays open")
	}
	if FolioStatus("open", Totals{}) != "open" {
		t.Fatal("empty folio is open, not settled")
	}
	if FolioStatus("closed", settled) != "closed" {
		t.Fatal("closed stays closed")
	}
}

func TestPaymentRecordStatus(t *testing.T) {
	for _, c := range []struct {
		op       string
		amt, ref int64
		want     string
	}{
		{"pending", 100, 0, "pending"}, {"failed", 100, 0, "failed"}, {"succeeded", 100, 0, "captured"},
		{"succeeded", 100, 40, "partially_refunded"}, {"succeeded", 100, 100, "refunded"},
	} {
		if got := PaymentRecordStatus(c.op, c.amt, c.ref); got != c.want {
			t.Errorf("%v: got %s", c, got)
		}
	}
}

func TestAllocateCredit(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	charges := []OpenCharge{{a, 100}, {b, 0}, {c, 300}}
	parts, err := AllocateCredit(charges, 250)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0] != (CreditPart{a, 100}) || parts[1] != (CreditPart{c, 150}) {
		t.Fatalf("unexpected parts %+v", parts)
	}
	_, err = AllocateCredit(charges, 401)
	var ae *httpx.Error
	if !errors.As(err, &ae) || ae.Code != httpx.CodeCreditExceeds {
		t.Fatalf("expected CREDIT_EXCEEDS_CHARGE, got %v", err)
	}
	if parts, _ := AllocateCredit(charges, 400); len(parts) != 2 {
		t.Fatal("exact remainder should be allowed")
	}
}
