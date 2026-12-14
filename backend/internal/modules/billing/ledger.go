// Package billing implements folios, immutable financial entries, payments and refunds through a
// provider interface, receipts, and invoices. Reservation state and payment state are independent:
// billing derives a reservation's payment status from posted entries but never changes its stay status.
package billing

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// Entry types and categories.
const (
	EntryCharge  = "charge"
	EntryCredit  = "credit"
	EntryPayment = "payment"
	EntryRefund  = "refund"

	CatRoom    = "room"
	CatFee     = "fee"
	CatTax     = "tax"
	CatOther   = "other"
	CatPayment = "payment"
)

// Entry is a folio entry to post.
type Entry struct {
	TenantID           uuid.UUID
	PropertyID         uuid.UUID
	FolioID            uuid.UUID
	Type               string
	Category           string
	CreditKind         *string
	AppliesTo          *uuid.UUID
	PaymentOperationID *uuid.UUID
	ReservationLineID  *uuid.UUID
	NightlyPriceID     *uuid.UUID
	AmountMinor        int64
	Currency           string
	BusinessDate       time.Time
	Description        string
	PostedBy           *uuid.UUID
}

// Post appends an immutable entry.
func Post(ctx context.Context, tx pgx.Tx, e Entry) (uuid.UUID, error) {
	id := ids.New()
	_, err := tx.Exec(ctx, `
		INSERT INTO folio_entries (tenant_id, property_id, id, folio_id, entry_type, category, credit_kind, applies_to_entry_id,
		  payment_operation_id, reservation_line_id, nightly_price_id, amount_minor, currency, business_date, description, posted_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		e.TenantID, e.PropertyID, id, e.FolioID, e.Type, e.Category, e.CreditKind, e.AppliesTo, e.PaymentOperationID,
		e.ReservationLineID, e.NightlyPriceID, e.AmountMinor, e.Currency, e.BusinessDate, e.Description, e.PostedBy)
	return id, err
}

// CreateFolio opens a folio for a reservation (or a standalone folio when reservationID is nil).
func CreateFolio(ctx context.Context, tx pgx.Tx, tenantID, propertyID uuid.UUID, reservationID, guestID *uuid.UUID, currency string) (uuid.UUID, error) {
	id := ids.New()
	_, err := tx.Exec(ctx, `INSERT INTO folios (tenant_id, property_id, id, reservation_id, guest_id, currency) VALUES ($1, $2, $3, $4, $5, $6)`,
		tenantID, propertyID, id, reservationID, guestID, currency)
	return id, err
}

// LockFolio takes the folio row lock that serialises every posting to that folio.
func LockFolio(ctx context.Context, tx pgx.Tx, folioID uuid.UUID) (currency string, reservationID *uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `SELECT currency, reservation_id FROM folios WHERE id = $1 FOR UPDATE`, folioID).Scan(&currency, &reservationID)
	return
}

// FolioForReservation returns the reservation's folio ID.
func FolioForReservation(ctx context.Context, tx pgx.Tx, reservationID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM folios WHERE reservation_id = $1`, reservationID).Scan(&id)
	return id, err
}

// NightCharge is a priced night to post as folio charges.
type NightCharge struct {
	NightlyPriceID uuid.UUID
	LineID         uuid.UUID
	LineNo         int
	Night          time.Time
	RateMinor      int64
	DiscountMinor  int64
	TaxMinor       int64
}

// PostNightCharges posts each night's room charge, its discount as a credit against that charge,
// and its tax as a separate charge. Business date is the stay night.
func PostNightCharges(ctx context.Context, tx pgx.Tx, tenantID, propertyID, folioID uuid.UUID, currency string, nights []NightCharge, actor *uuid.UUID) error {
	discount := "discount"
	for _, n := range nights {
		lineID, priceID := n.LineID, n.NightlyPriceID
		if n.RateMinor == 0 {
			// Zero-rate nights (complimentary) post nothing; entries must be positive.
			continue
		}
		desc := fmt.Sprintf("Room %d, night of %s", n.LineNo, dates.Format(n.Night))
		chargeID, err := Post(ctx, tx, Entry{TenantID: tenantID, PropertyID: propertyID, FolioID: folioID, Type: EntryCharge, Category: CatRoom,
			ReservationLineID: &lineID, NightlyPriceID: &priceID, AmountMinor: n.RateMinor, Currency: currency, BusinessDate: n.Night,
			Description: desc, PostedBy: actor})
		if err != nil {
			return err
		}
		if n.DiscountMinor > 0 {
			if _, err := Post(ctx, tx, Entry{TenantID: tenantID, PropertyID: propertyID, FolioID: folioID, Type: EntryCredit, Category: CatRoom,
				CreditKind: &discount, AppliesTo: &chargeID, ReservationLineID: &lineID, NightlyPriceID: &priceID, AmountMinor: n.DiscountMinor,
				Currency: currency, BusinessDate: n.Night, Description: "Discount, " + desc, PostedBy: actor}); err != nil {
				return err
			}
		}
		if n.TaxMinor > 0 {
			if _, err := Post(ctx, tx, Entry{TenantID: tenantID, PropertyID: propertyID, FolioID: folioID, Type: EntryCharge, Category: CatTax,
				ReservationLineID: &lineID, NightlyPriceID: &priceID, AmountMinor: n.TaxMinor, Currency: currency, BusinessDate: n.Night,
				Description: "Tax, " + desc, PostedBy: actor}); err != nil {
				return err
			}
		}
	}
	return nil
}

// CreditNights reverses the uncredited remainder of every nightly room and tax charge on the
// folio for nights on or after fromNight (optionally limited to one reservation line). Used for
// cancellation, no-show, and early departure. Credits post on businessDate. It returns the
// room-category amount credited.
func CreditNights(ctx context.Context, tx pgx.Tx, folioID uuid.UUID, fromNight time.Time, lineID *uuid.UUID, kind string, businessDate time.Time, actor *uuid.UUID) (int64, error) {
	return creditWhere(ctx, tx, folioID, `np.night >= $2 AND ($3::uuid IS NULL OR e.reservation_line_id = $3)`, []any{fromNight, lineID}, kind, businessDate, actor)
}

// CreditPrices reverses the charges posted for specific nightly price snapshots (repricing and
// date changes).
func CreditPrices(ctx context.Context, tx pgx.Tx, folioID uuid.UUID, priceIDs []uuid.UUID, kind string, businessDate time.Time, actor *uuid.UUID) (int64, error) {
	if len(priceIDs) == 0 {
		return 0, nil
	}
	return creditWhere(ctx, tx, folioID, `e.nightly_price_id = ANY($2)`, []any{priceIDs}, kind, businessDate, actor)
}

func creditWhere(ctx context.Context, tx pgx.Tx, folioID uuid.UUID, where string, args []any, kind string, businessDate time.Time, actor *uuid.UUID) (int64, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.tenant_id, e.property_id, e.id, e.category, e.reservation_line_id, e.nightly_price_id, e.currency, np.night,
		       e.amount_minor - coalesce((SELECT sum(c.amount_minor) FROM folio_entries c WHERE c.applies_to_entry_id = e.id), 0)
		FROM folio_entries e JOIN nightly_prices np ON np.id = e.nightly_price_id
		WHERE e.folio_id = $1 AND e.entry_type = 'charge' AND `+where+`
		ORDER BY np.night, e.id`, append([]any{folioID}, args...)...)
	if err != nil {
		return 0, err
	}
	type open struct {
		tenant, property, id uuid.UUID
		category             string
		line, price          *uuid.UUID
		currency             string
		night                time.Time
		remaining            int64
	}
	var list []open
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.tenant, &o.property, &o.id, &o.category, &o.line, &o.price, &o.currency, &o.night, &o.remaining); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total int64
	for _, o := range list {
		if o.remaining <= 0 {
			continue
		}
		id := o.id
		if _, err := Post(ctx, tx, Entry{TenantID: o.tenant, PropertyID: o.property, FolioID: folioID, Type: EntryCredit, Category: o.category,
			CreditKind: &kind, AppliesTo: &id, ReservationLineID: o.line, NightlyPriceID: o.price, AmountMinor: o.remaining,
			Currency: o.currency, BusinessDate: businessDate, Description: fmt.Sprintf("Credit (%s), night of %s", kind, dates.Format(o.night)),
			PostedBy: actor}); err != nil {
			return 0, err
		}
		if o.category == CatRoom {
			total += o.remaining
		}
	}
	return total, nil
}

// Totals summarises a folio.
type Totals struct {
	Charges  int64 `json:"chargesMinor"`
	Credits  int64 `json:"creditsMinor"`
	Payments int64 `json:"paymentsMinor"`
	Refunds  int64 `json:"refundsMinor"`
	Tax      int64 `json:"taxMinor"`
	Balance  int64 `json:"balanceMinor"`
}

// Due is what the guest owes for posted charges after credits.
func (t Totals) Due() int64 { return t.Charges - t.Credits }

// NetPaid is collected cash after refunds.
func (t Totals) NetPaid() int64 { return t.Payments - t.Refunds }

// FolioTotals sums posted entries.
func FolioTotals(ctx context.Context, tx pgx.Tx, folioID uuid.UUID) (Totals, error) {
	var t Totals
	err := tx.QueryRow(ctx, `
		SELECT coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'charge'), 0),
		       coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'credit'), 0),
		       coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'payment'), 0),
		       coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'refund'), 0),
		       coalesce(sum(CASE WHEN category = 'tax' AND entry_type = 'charge' THEN amount_minor
		                         WHEN category = 'tax' AND entry_type = 'credit' THEN -amount_minor ELSE 0 END), 0)
		FROM folio_entries WHERE folio_id = $1`, folioID).Scan(&t.Charges, &t.Credits, &t.Payments, &t.Refunds, &t.Tax)
	t.Balance = t.Due() - t.NetPaid()
	return t, err
}

// PaymentStatus derives a reservation's payment state from folio totals.
func PaymentStatus(t Totals) string {
	switch net := t.NetPaid(); {
	case net <= 0 && t.Refunds > 0:
		return "refunded"
	case net <= 0:
		return "unpaid"
	case net < t.Due():
		return "partially_paid"
	default:
		return "paid"
	}
}

// RefreshReservationPaymentStatus recomputes the payment status of the folio's reservation.
func RefreshReservationPaymentStatus(ctx context.Context, tx pgx.Tx, folioID uuid.UUID) error {
	var resID *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT reservation_id FROM folios WHERE id = $1`, folioID).Scan(&resID); err != nil {
		return err
	}
	if resID == nil {
		return nil
	}
	t, err := FolioTotals(ctx, tx, folioID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE reservations SET payment_status = $2, updated_at = now() WHERE id = $1`, *resID, PaymentStatus(t))
	return err
}

// NextDocumentNumber allocates the next per-property invoice or receipt sequence value. The row
// lock is held until commit, so numbers are unique and gapless per property.
func NextDocumentNumber(ctx context.Context, tx pgx.Tx, tenantID, propertyID uuid.UUID, kind string) (int64, error) {
	var n int64
	err := tx.QueryRow(ctx, `
		INSERT INTO document_sequences (tenant_id, property_id, kind, next_value) VALUES ($1, $2, $3, 2)
		ON CONFLICT (property_id, kind) DO UPDATE SET next_value = document_sequences.next_value + 1
		RETURNING next_value - 1`, tenantID, propertyID, kind).Scan(&n)
	return n, err
}

// UncreditedNightCharges sums the uncredited remainder of the folio's nightly room and tax charges
// for stay nights in [from, before) (before may be nil for no upper bound). It is the amount a
// CreditNights call from the same night would reverse.
func UncreditedNightCharges(ctx context.Context, tx pgx.Tx, folioID uuid.UUID, from time.Time, before *time.Time) (int64, error) {
	var total int64
	err := tx.QueryRow(ctx, `
		SELECT coalesce(sum(e.amount_minor - coalesce((SELECT sum(c.amount_minor) FROM folio_entries c WHERE c.applies_to_entry_id = e.id), 0)), 0)
		FROM folio_entries e JOIN nightly_prices np ON np.id = e.nightly_price_id
		WHERE e.folio_id = $1 AND e.entry_type = 'charge' AND np.night >= $2 AND ($3::date IS NULL OR np.night < $3)`,
		folioID, from, before).Scan(&total)
	return total, err
}

// InvoiceTaxBreakdown groups the folio's net room charges (taxable base) and net tax by the tax
// mode and rate persisted on their nightly price snapshots. Charges without recorded tax inputs
// (manual postings, and nights priced before migration 0008) form an "unattributed" group, so the
// breakdown always reconciles with the folio's tax total.
func InvoiceTaxBreakdown(ctx context.Context, tx pgx.Tx, folioID uuid.UUID, currency string) ([]policy.TaxLine, error) {
	rows, err := tx.Query(ctx, `
		WITH net AS (
		  SELECT e.category, np.tax_mode, np.tax_rate_bps,
		         CASE WHEN e.entry_type = 'charge' THEN e.amount_minor ELSE -e.amount_minor END AS amount
		  FROM folio_entries e LEFT JOIN nightly_prices np ON np.id = e.nightly_price_id
		  WHERE e.folio_id = $1 AND e.entry_type IN ('charge', 'credit') AND e.category IN ('room', 'tax'))
		SELECT tax_mode, tax_rate_bps,
		       coalesce(sum(amount) FILTER (WHERE category = 'room'), 0),
		       coalesce(sum(amount) FILTER (WHERE category = 'tax'), 0)
		FROM net GROUP BY tax_mode, tax_rate_bps
		ORDER BY tax_rate_bps NULLS LAST, tax_mode NULLS LAST`, folioID)
	if err != nil {
		return nil, err
	}
	out := []policy.TaxLine{}
	for rows.Next() {
		var l policy.TaxLine
		var taxable, tax int64
		if err := rows.Scan(&l.Mode, &l.RateBps, &taxable, &tax); err != nil {
			rows.Close()
			return nil, err
		}
		if taxable == 0 && tax == 0 {
			continue
		}
		l.Taxable, l.Tax, l.Unattributed = money.New(taxable, currency), money.New(tax, currency), l.Mode == nil
		out = append(out, l)
	}
	rows.Close()
	return out, rows.Err()
}
