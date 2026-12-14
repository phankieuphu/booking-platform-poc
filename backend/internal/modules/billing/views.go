package billing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// FolioEntryView is a charge or credit (credits have negative amounts).
type FolioEntryView struct {
	EntryID      uuid.UUID   `json:"entryId"`
	FolioID      uuid.UUID   `json:"folioId"`
	Kind         string      `json:"kind"`
	Description  string      `json:"description"`
	BusinessDate string      `json:"businessDate"`
	Amount       money.Money `json:"amount"`
	CreatedAt    time.Time   `json:"createdAt"`
}

// PaymentRecord is a captured (or pending / failed) payment.
type PaymentRecord struct {
	PaymentID           uuid.UUID   `json:"paymentId"`
	FolioID             uuid.UUID   `json:"folioId"`
	Amount              money.Money `json:"amount"`
	RefundedTotal       money.Money `json:"refundedTotal"`
	Method              string      `json:"method"`
	Status              string      `json:"status"`
	ProviderOperationID *string     `json:"providerOperationId"`
	ReceiptID           *uuid.UUID  `json:"receiptId"`
	CreatedAt           time.Time   `json:"createdAt"`
}

// RefundRecord is a refund of a captured payment.
type RefundRecord struct {
	RefundID  uuid.UUID   `json:"refundId"`
	PaymentID uuid.UUID   `json:"paymentId"`
	Amount    money.Money `json:"amount"`
	Reason    string      `json:"reason"`
	Status    string      `json:"status"`
	ReceiptID *uuid.UUID  `json:"receiptId"`
	CreatedAt time.Time   `json:"createdAt"`
}

// InvoiceSummary is an issued invoice.
type InvoiceSummary struct {
	InvoiceID     uuid.UUID   `json:"invoiceId"`
	InvoiceNumber string      `json:"invoiceNumber"`
	FolioID       uuid.UUID   `json:"folioId"`
	IssuedAt      time.Time   `json:"issuedAt"`
	BusinessDate  string      `json:"businessDate"`
	Total         money.Money `json:"total"`
	TaxTotal      money.Money `json:"taxTotal"`
	Status        string      `json:"status"`
}

// InvoiceLine is one snapshot line of an invoice.
type InvoiceLine struct {
	LineID       uuid.UUID   `json:"lineId"`
	Description  string      `json:"description"`
	BusinessDate string      `json:"businessDate"`
	Quantity     int         `json:"quantity"`
	UnitAmount   money.Money `json:"unitAmount"`
	LineTotal    money.Money `json:"lineTotal"`
}

// InvoiceDetail is the full immutable invoice snapshot.
type InvoiceDetail struct {
	InvoiceSummary
	PropertyName     string        `json:"propertyName"`
	GuestName        string        `json:"guestName"`
	GuestEmail       *string       `json:"guestEmail"`
	BookingReference *string       `json:"bookingReference"`
	Lines            []InvoiceLine `json:"lines"`
	FooterText       *string       `json:"footerText"`
	Paid             money.Money   `json:"paid"`
	BalanceDue       money.Money   `json:"balanceDue"`
	// PolicyVersionID, Numbering, and TaxBreakdown record the rules in force at issue. They are null
	// on invoices issued before policy versioning (migration 0008), whose snapshot is unchanged.
	PolicyVersionID *uuid.UUID        `json:"policyVersionId"`
	Numbering       *InvoiceNumbering `json:"numbering"`
	TaxBreakdown    *[]policy.TaxLine `json:"taxBreakdown"`
}

// InvoiceNumbering explains an invoice number: prefix + sequence padded to minDigits.
type InvoiceNumbering struct {
	Prefix    string `json:"prefix"`
	MinDigits int    `json:"minDigits"`
	Sequence  int64  `json:"sequence"`
}

// ReceiptDetail is a payment or refund receipt.
type ReceiptDetail struct {
	ReceiptID        uuid.UUID   `json:"receiptId"`
	ReceiptNumber    string      `json:"receiptNumber"`
	PaymentID        uuid.UUID   `json:"paymentId"`
	FolioID          uuid.UUID   `json:"folioId"`
	PropertyName     string      `json:"propertyName"`
	GuestName        string      `json:"guestName"`
	BookingReference *string     `json:"bookingReference"`
	Amount           money.Money `json:"amount"`
	Method           string      `json:"method"`
	Kind             string      `json:"kind"`
	IssuedAt         time.Time   `json:"issuedAt"`
}

// FolioSummary is a folio list row.
type FolioSummary struct {
	FolioID          uuid.UUID   `json:"folioId"`
	PropertyID       uuid.UUID   `json:"propertyId"`
	ReservationID    *uuid.UUID  `json:"reservationId"`
	BookingReference *string     `json:"bookingReference"`
	GuestName        string      `json:"guestName"`
	Status           string      `json:"status"`
	ChargesTotal     money.Money `json:"chargesTotal"`
	PaymentsTotal    money.Money `json:"paymentsTotal"`
	RefundsTotal     money.Money `json:"refundsTotal"`
	BalanceDue       money.Money `json:"balanceDue"`
	UpdatedAt        time.Time   `json:"updatedAt"`
}

// FolioDetail is a folio with its entries, payments, refunds, and invoices.
type FolioDetail struct {
	FolioSummary
	Entries  []FolioEntryView `json:"entries"`
	Payments []PaymentRecord  `json:"payments"`
	Refunds  []RefundRecord   `json:"refunds"`
	Invoices []InvoiceSummary `json:"invoices"`
}

// AsyncOperation is the status of a provider-backed payment operation.
type AsyncOperation struct {
	OperationID uuid.UUID      `json:"operationId"`
	StatusURL   string         `json:"statusUrl"`
	Status      string         `json:"status"`
	Result      any            `json:"result,omitempty"`
	Error       map[string]any `json:"error,omitempty"`
}

func declinedProblem(code *string) map[string]any {
	reason := "payment_failed"
	if code != nil {
		reason = *code
	}
	return map[string]any{"status": 402, "code": httpx.CodePaymentDeclined, "title": "Payment Required",
		"detail": "the payment provider declined the operation (" + reason + ")", "providerCode": reason}
}

// folioSummarySelect computes totals per folio; $1 is the property.
const folioSummarySelect = `
	SELECT f.id, f.property_id, f.reservation_id, r.booking_reference,
	       coalesce(g.first_name || ' ' || g.last_name, ''), f.status, f.currency,
	       t.charges, t.credits, t.payments, t.refunds, t.tax, greatest(f.created_at, coalesce(t.last_posted, f.created_at)), f.created_at
	FROM folios f
	LEFT JOIN reservations r ON r.id = f.reservation_id
	LEFT JOIN guests g ON g.id = coalesce(f.guest_id, r.primary_guest_id)
	CROSS JOIN LATERAL (
	  SELECT coalesce(sum(e.amount_minor) FILTER (WHERE e.entry_type = 'charge'), 0) AS charges,
	         coalesce(sum(e.amount_minor) FILTER (WHERE e.entry_type = 'credit'), 0) AS credits,
	         coalesce(sum(e.amount_minor) FILTER (WHERE e.entry_type = 'payment'), 0) AS payments,
	         coalesce(sum(e.amount_minor) FILTER (WHERE e.entry_type = 'refund'), 0) AS refunds,
	         coalesce(sum(CASE WHEN e.category = 'tax' AND e.entry_type = 'charge' THEN e.amount_minor
	                           WHEN e.category = 'tax' AND e.entry_type = 'credit' THEN -e.amount_minor ELSE 0 END), 0) AS tax,
	         max(e.posted_at) AS last_posted
	  FROM folio_entries e WHERE e.folio_id = f.id) t
	WHERE f.property_id = $1`

func scanFolioSummary(row pgx.Row) (FolioSummary, time.Time, error) {
	var s FolioSummary
	var status, currency string
	var t Totals
	var created time.Time
	err := row.Scan(&s.FolioID, &s.PropertyID, &s.ReservationID, &s.BookingReference, &s.GuestName, &status, &currency,
		&t.Charges, &t.Credits, &t.Payments, &t.Refunds, &t.Tax, &s.UpdatedAt, &created)
	if err != nil {
		return s, created, err
	}
	t.Balance = t.Due() - t.NetPaid()
	s.Status = FolioStatus(status, t)
	s.ChargesTotal = money.New(t.Due(), currency)
	s.PaymentsTotal = money.New(t.Payments, currency)
	s.RefundsTotal = money.New(t.Refunds, currency)
	s.BalanceDue = money.New(t.Balance, currency)
	return s, created, nil
}

// loadFolio reads a folio of the property; other properties' and tenants' folios are 404.
func loadFolio(ctx context.Context, tx pgx.Tx, propertyID, folioID uuid.UUID) (*FolioDetail, error) {
	s, _, err := scanFolioSummary(tx.QueryRow(ctx, folioSummarySelect+` AND f.id = $2`, propertyID, folioID))
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("folio")
	}
	if err != nil {
		return nil, err
	}
	d := &FolioDetail{FolioSummary: s, Entries: []FolioEntryView{}, Payments: []PaymentRecord{}, Refunds: []RefundRecord{}, Invoices: []InvoiceSummary{}}
	rows, err := tx.Query(ctx, `SELECT id, entry_type, category, credit_kind, description, business_date, amount_minor, currency, posted_at
		FROM folio_entries WHERE folio_id = $1 AND entry_type IN ('charge', 'credit') ORDER BY business_date, posted_at, id`, folioID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e FolioEntryView
		var typ, cat, currency string
		var ck *string
		var bd time.Time
		var amount int64
		if err := rows.Scan(&e.EntryID, &typ, &cat, &ck, &e.Description, &bd, &amount, &currency, &e.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		e.FolioID, e.Kind, e.BusinessDate = folioID, EntryKind(typ, cat, ck), dates.Format(bd)
		e.Amount = money.New(SignedAmount(typ, amount), currency)
		d.Entries = append(d.Entries, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, paymentSelect+` WHERE o.folio_id = $1 AND o.kind = 'capture' ORDER BY o.created_at, o.id`, folioID)
	if err != nil {
		return nil, err
	}
	if d.Payments, err = pgx.CollectRows(rows, scanPayment); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, refundSelect+` WHERE o.folio_id = $1 AND o.kind = 'refund' ORDER BY o.created_at, o.id`, folioID)
	if err != nil {
		return nil, err
	}
	if d.Refunds, err = pgx.CollectRows(rows, scanRefund); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, invoiceSummarySelect+` WHERE i.folio_id = $1 ORDER BY i.sequence`, folioID)
	if err != nil {
		return nil, err
	}
	if d.Invoices, err = pgx.CollectRows(rows, scanInvoiceSummary); err != nil {
		return nil, err
	}
	if d.Payments == nil {
		d.Payments = []PaymentRecord{}
	}
	if d.Refunds == nil {
		d.Refunds = []RefundRecord{}
	}
	if d.Invoices == nil {
		d.Invoices = []InvoiceSummary{}
	}
	return d, nil
}

const paymentSelect = `
	SELECT o.id, o.folio_id, o.amount_minor, o.currency, o.method, o.status, o.provider_operation_id, rc.id, o.created_at,
	       coalesce((SELECT sum(x.amount_minor) FROM payment_operations x
	                 WHERE x.original_payment_id = o.id AND x.kind = 'refund' AND x.status = 'succeeded'), 0)
	FROM payment_operations o LEFT JOIN receipts rc ON rc.payment_operation_id = o.id`

func scanPayment(row pgx.CollectableRow) (PaymentRecord, error) {
	var p PaymentRecord
	var amount, refunded int64
	var currency, status string
	err := row.Scan(&p.PaymentID, &p.FolioID, &amount, &currency, &p.Method, &status, &p.ProviderOperationID, &p.ReceiptID, &p.CreatedAt, &refunded)
	p.Amount, p.RefundedTotal = money.New(amount, currency), money.New(refunded, currency)
	p.Status = PaymentRecordStatus(status, amount, refunded)
	return p, err
}

const refundSelect = `
	SELECT o.id, o.original_payment_id, o.amount_minor, o.currency, o.reason, o.status, rc.id, o.created_at
	FROM payment_operations o LEFT JOIN receipts rc ON rc.payment_operation_id = o.id`

func scanRefund(row pgx.CollectableRow) (RefundRecord, error) {
	var r RefundRecord
	var amount int64
	var currency string
	err := row.Scan(&r.RefundID, &r.PaymentID, &amount, &currency, &r.Reason, &r.Status, &r.ReceiptID, &r.CreatedAt)
	r.Amount = money.New(amount, currency)
	return r, err
}

func loadPayment(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (PaymentRecord, error) {
	rows, err := tx.Query(ctx, paymentSelect+` WHERE o.id = $1 AND o.property_id = $2 AND o.kind = 'capture'`, id, propertyID)
	if err != nil {
		return PaymentRecord{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPayment)
	if db.IsNoRows(err) {
		return p, httpx.NotFound("payment")
	}
	return p, err
}

func loadRefund(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (RefundRecord, error) {
	rows, err := tx.Query(ctx, refundSelect+` WHERE o.id = $1 AND o.property_id = $2 AND o.kind = 'refund'`, id, propertyID)
	if err != nil {
		return RefundRecord{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRefund)
	if db.IsNoRows(err) {
		return r, httpx.NotFound("refund")
	}
	return r, err
}

const invoiceSummarySelect = `
	SELECT i.id, i.invoice_number, i.folio_id, i.issued_at, i.business_date, i.total_minor, i.tax_minor, i.currency, i.status
	FROM invoices i`

func scanInvoiceSummary(row pgx.CollectableRow) (InvoiceSummary, error) {
	var s InvoiceSummary
	var bd time.Time
	var total, tax int64
	var currency string
	err := row.Scan(&s.InvoiceID, &s.InvoiceNumber, &s.FolioID, &s.IssuedAt, &bd, &total, &tax, &currency, &s.Status)
	s.BusinessDate, s.Total, s.TaxTotal = dates.Format(bd), money.New(total, currency), money.New(tax, currency)
	return s, err
}

func loadInvoice(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (*InvoiceDetail, error) {
	var d InvoiceDetail
	var bd time.Time
	var total, tax, paid, balance int64
	var currency string
	var billTo struct {
		GuestName        string  `json:"guestName"`
		GuestEmail       *string `json:"guestEmail"`
		BookingReference *string `json:"bookingReference"`
	}
	err := tx.QueryRow(ctx, `
		SELECT i.id, i.invoice_number, i.folio_id, i.issued_at, i.business_date, i.total_minor, i.tax_minor, i.currency, i.status,
		       i.paid_minor, i.balance_minor, i.bill_to, i.footer_text, p.name, i.policy_version_id, i.numbering, i.tax_breakdown
		FROM invoices i JOIN properties p ON p.id = i.property_id WHERE i.id = $1 AND i.property_id = $2`, id, propertyID).
		Scan(&d.InvoiceID, &d.InvoiceNumber, &d.FolioID, &d.IssuedAt, &bd, &total, &tax, &currency, &d.Status, &paid, &balance,
			&billTo, &d.FooterText, &d.PropertyName, &d.PolicyVersionID, &d.Numbering, &d.TaxBreakdown)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("invoice")
	}
	if err != nil {
		return nil, err
	}
	d.BusinessDate, d.Total, d.TaxTotal = dates.Format(bd), money.New(total, currency), money.New(tax, currency)
	d.Paid, d.BalanceDue = money.New(paid, currency), money.New(balance, currency)
	d.GuestName, d.GuestEmail, d.BookingReference = billTo.GuestName, billTo.GuestEmail, billTo.BookingReference
	rows, err := tx.Query(ctx, `SELECT id, description, business_date, amount_minor FROM invoice_lines WHERE invoice_id = $1 ORDER BY line_no`, id)
	if err != nil {
		return nil, err
	}
	d.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvoiceLine, error) {
		var l InvoiceLine
		var lbd time.Time
		var amount int64
		err := r.Scan(&l.LineID, &l.Description, &lbd, &amount)
		l.BusinessDate, l.Quantity = dates.Format(lbd), 1
		l.UnitAmount, l.LineTotal = money.New(amount, currency), money.New(amount, currency)
		return l, err
	})
	if d.Lines == nil {
		d.Lines = []InvoiceLine{}
	}
	return &d, err
}

func loadReceipt(ctx context.Context, tx pgx.Tx, propertyID, id uuid.UUID) (*ReceiptDetail, error) {
	var d ReceiptDetail
	var amount int64
	var currency string
	err := tx.QueryRow(ctx, `
		SELECT rc.id, rc.receipt_number, rc.payment_id, rc.folio_id, p.name, coalesce(g.first_name || ' ' || g.last_name, ''),
		       r.booking_reference, rc.amount_minor, rc.currency, rc.method, rc.kind, rc.issued_at
		FROM receipts rc
		JOIN properties p ON p.id = rc.property_id
		JOIN folios f ON f.id = rc.folio_id
		LEFT JOIN reservations r ON r.id = f.reservation_id
		LEFT JOIN guests g ON g.id = coalesce(f.guest_id, r.primary_guest_id)
		WHERE rc.id = $1 AND rc.property_id = $2`, id, propertyID).
		Scan(&d.ReceiptID, &d.ReceiptNumber, &d.PaymentID, &d.FolioID, &d.PropertyName, &d.GuestName, &d.BookingReference,
			&amount, &currency, &d.Method, &d.Kind, &d.IssuedAt)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("receipt")
	}
	d.Amount = money.New(amount, currency)
	return &d, err
}
