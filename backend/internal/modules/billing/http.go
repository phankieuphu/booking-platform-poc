package billing

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/policy"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/idempotency"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

func (m *Module) inTx(c *gin.Context, fn db.TxFunc) error {
	return m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), fn)
}

func statusURL(propertyID, opID uuid.UUID) string {
	return fmt.Sprintf("/api/v1/properties/%s/payment-operations/%s", propertyID, opID)
}

// ---- Folios ----

type folioCursor struct {
	At time.Time `json:"at"`
	ID uuid.UUID `json:"id"`
}

func (m *Module) listFolios(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	status, err := httpx.QueryEnum(c, "status", "open", "settled", "closed")
	if err != nil {
		return err
	}
	var cur folioCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	type row struct {
		s       FolioSummary
		created time.Time
	}
	var items []row
	// Derived status filtering happens in Go, so scan in pages until enough rows match.
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		after, afterID, hasAfter := cur.At, cur.ID, has
		for len(items) <= page.Limit {
			rows, err := tx.Query(ctx, folioSummarySelect+`
				AND ($2 = '' OR r.booking_reference ILIKE '%' || $2 || '%' OR g.last_name ILIKE $2 || '%')
				AND ($3::boolean = false OR (f.created_at, f.id) < ($4, $5))
				ORDER BY f.created_at DESC, f.id DESC LIMIT 200`, prop.ID, q, hasAfter, after, afterID)
			if err != nil {
				return err
			}
			n := 0
			for rows.Next() {
				n++
				s, created, err := scanFolioSummary(rows)
				if err != nil {
					rows.Close()
					return err
				}
				after, afterID, hasAfter = created, s.FolioID, true
				if status == "" || s.Status == status {
					items = append(items, row{s, created})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if n < 200 {
				break
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	out := httpx.Paginate(items, page.Limit, func(r row) any { return folioCursor{r.created, r.s.FolioID} })
	list := httpx.List[FolioSummary]{Items: make([]FolioSummary, len(out.Items)), NextCursor: out.NextCursor}
	for i, r := range out.Items {
		list.Items[i] = r.s
	}
	c.JSON(http.StatusOK, list)
	return nil
}

func (m *Module) getFolio(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "folioId", "folio")
	if err != nil {
		return err
	}
	var d *FolioDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		d, err = loadFolio(ctx, tx, auth.PropertyFrom(c).ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, d)
	return nil
}

func (m *Module) getReservationFolio(c *gin.Context) error {
	resID, err := httpx.PathUUID(c, "reservationId", "reservation")
	if err != nil {
		return err
	}
	prop := auth.PropertyFrom(c)
	var d *FolioDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var folioID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM folios WHERE reservation_id = $1 AND property_id = $2`, resID, prop.ID).Scan(&folioID); err != nil {
			if db.IsNoRows(err) {
				return httpx.NotFound("folio")
			}
			return err
		}
		d, err = loadFolio(ctx, tx, prop.ID, folioID)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, d)
	return nil
}

// lockPropertyFolio locks a folio of the current property and checks it is open.
func lockPropertyFolio(ctx context.Context, tx pgx.Tx, propertyID, folioID uuid.UUID) (string, error) {
	var currency, status string
	err := tx.QueryRow(ctx, `SELECT currency, status FROM folios WHERE id = $1 AND property_id = $2 FOR UPDATE`, folioID, propertyID).
		Scan(&currency, &status)
	if db.IsNoRows(err) {
		return "", httpx.NotFound("folio")
	}
	if err != nil {
		return "", err
	}
	if status != "open" {
		return "", httpx.Conflict("FOLIO_CLOSED", "the folio is closed")
	}
	return currency, nil
}

type chargeInput struct {
	Kind             string     `json:"kind" binding:"required,oneof=room_charge room_discount room_credit fee tax service_charge"`
	Description      string     `json:"description" binding:"required,min=1,max=300"`
	BusinessDate     string     `json:"businessDate" binding:"required,date"`
	AmountMinor      int64      `json:"amountMinor" binding:"required,gt=0,lte=9007199254740991"`
	Currency         string     `json:"currency" binding:"required,currency"`
	AppliesToEntryID *uuid.UUID `json:"appliesToEntryId"`
}

// postCharge posts a manual charge, or a credit against room charges. Credits never exceed the
// uncredited remainder of the charges they apply to.
func (m *Module) postCharge(c *gin.Context) error {
	folioID, err := httpx.PathUUID(c, "folioId", "folio")
	if err != nil {
		return err
	}
	var in chargeInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	bd, _ := dates.Parse(in.BusinessDate)
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var d *FolioDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		currency, err := lockPropertyFolio(ctx, tx, prop.ID, folioID)
		if err != nil {
			return err
		}
		if currency != in.Currency {
			return httpx.Invalid(httpx.Field("currency", "currency_mismatch", "must match the folio currency "+currency))
		}
		var posted []uuid.UUID
		if category, ok := ChargeCategory(in.Kind); ok {
			if in.AppliesToEntryID != nil {
				return httpx.Invalid(httpx.Field("appliesToEntryId", "not_allowed", "only credits apply to an entry"))
			}
			id, err := Post(ctx, tx, Entry{TenantID: p.TenantID, PropertyID: prop.ID, FolioID: folioID, Type: EntryCharge, Category: category,
				AmountMinor: in.AmountMinor, Currency: currency, BusinessDate: bd, Description: in.Description, PostedBy: &p.IdentityID})
			if err != nil {
				return err
			}
			posted = append(posted, id)
		} else {
			creditKind, _ := CreditKindFor(in.Kind)
			rows, err := tx.Query(ctx, `
				SELECT e.id, e.amount_minor - coalesce((SELECT sum(x.amount_minor) FROM folio_entries x WHERE x.applies_to_entry_id = e.id), 0)
				FROM folio_entries e
				WHERE e.folio_id = $1 AND e.entry_type = 'charge' AND e.category = 'room' AND ($2::uuid IS NULL OR e.id = $2)
				ORDER BY e.business_date, e.posted_at, e.id`, folioID, in.AppliesToEntryID)
			if err != nil {
				return err
			}
			open, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OpenCharge])
			if err != nil {
				return err
			}
			if in.AppliesToEntryID != nil && len(open) == 0 {
				return httpx.Invalid(httpx.Field("appliesToEntryId", "not_found", "room charge not found on this folio"))
			}
			parts, err := AllocateCredit(open, in.AmountMinor)
			if err != nil {
				return err
			}
			for _, part := range parts {
				charge := part.ChargeID
				id, err := Post(ctx, tx, Entry{TenantID: p.TenantID, PropertyID: prop.ID, FolioID: folioID, Type: EntryCredit, Category: CatRoom,
					CreditKind: &creditKind, AppliesTo: &charge, AmountMinor: part.Amount, Currency: currency, BusinessDate: bd,
					Description: in.Description, PostedBy: &p.IdentityID})
				if err != nil {
					return err
				}
				posted = append(posted, id)
			}
		}
		if err := RefreshReservationPaymentStatus(ctx, tx, folioID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "folio.entry_posted", TargetType: "folio", TargetID: folioID.String(), Reason: in.Description, RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"kind": in.Kind, "amountMinor": in.AmountMinor, "entryIds": posted}}); err != nil {
			return err
		}
		d, err = loadFolio(ctx, tx, prop.ID, folioID)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, d)
	return nil
}

// ---- Payments and refunds ----

type paymentInput struct {
	AmountMinor    int64  `json:"amountMinor" binding:"required,gt=0,lte=9007199254740991"`
	Currency       string `json:"currency" binding:"required,currency"`
	Method         string `json:"method" binding:"required,oneof=cash card_terminal bank_transfer simulated_online"`
	SimulatorToken string `json:"simulatorToken" binding:"max=64"`
	Note           string `json:"note" binding:"max=500"`
}

const (
	scopeCapture = "billing.payment"
	scopeRefund  = "billing.refund"
)

func (m *Module) recordPayment(c *gin.Context) error {
	folioID, err := httpx.PathUUID(c, "folioId", "folio")
	if err != nil {
		return err
	}
	key, err := idempotency.Key(c)
	if err != nil {
		return err
	}
	var in paymentInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if in.SimulatorToken != "" {
		if in.Method != MethodSimulated {
			return httpx.Invalid(httpx.Field("simulatorToken", "not_allowed", "only simulated_online payments take a simulator token"))
		}
		if !ValidToken(in.SimulatorToken) {
			return httpx.Invalid(httpx.Field("simulatorToken", "unknown", "unknown simulator token"))
		}
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	fp := idempotency.Fingerprint(prop.ID, folioID, in)
	var opID uuid.UUID
	fresh := false
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		prior, err := idempotency.Begin(ctx, tx, p.TenantID, scopeCapture, key, fp)
		if err != nil {
			return err
		}
		if prior != nil {
			opID = prior.ResourceID
			return nil
		}
		if _, err := lockPropertyFolio(ctx, tx, prop.ID, folioID); err != nil {
			return err
		}
		opID, err = m.Payments.RequestCapture(ctx, tx, CaptureRequest{TenantID: p.TenantID, PropertyID: prop.ID, FolioID: folioID,
			AmountMinor: in.AmountMinor, Currency: in.Currency, Method: in.Method, Purpose: "payment", Token: in.SimulatorToken,
			Note: in.Note, RequestedBy: &p.IdentityID, BusinessDate: prop.BusinessDate(m.Clock.Now())})
		if err != nil {
			return err
		}
		fresh = true
		status := http.StatusCreated
		if IsAsync(in.Method) {
			status = http.StatusAccepted
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "payment.requested", TargetType: "payment", TargetID: opID.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"folioId": folioID, "amountMinor": in.AmountMinor, "method": in.Method}}); err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, p.TenantID, scopeCapture, key, status, "payment_operation", opID)
	})
	if err != nil {
		return err
	}
	if fresh && IsAsync(in.Method) {
		m.processInline(c.Request.Context(), p.TenantID, opID)
	}
	return m.renderOperation(c, opID)
}

// processInline attempts the provider call synchronously; the worker reconciles on failure.
func (m *Module) processInline(ctx context.Context, tenantID, opID uuid.UUID) {
	if err := m.Payments.Process(ctx, tenantID, opID); err != nil {
		slog.InfoContext(ctx, "payment operation deferred to worker", "operationId", opID, "err", err)
	}
}

// renderOperation answers a payment or refund submission: 201 with the record once the operation
// is final and succeeded (or manual), otherwise 202 with the async operation status.
func (m *Module) renderOperation(c *gin.Context, opID uuid.UUID) error {
	prop := auth.PropertyFrom(c)
	var status int
	var body any
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		op, err := m.operation(ctx, tx, prop.ID, opID)
		if err != nil {
			return err
		}
		if op.Status == "succeeded" {
			status, body = http.StatusCreated, op.Result
		} else {
			status, body = http.StatusAccepted, op
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.JSON(status, body)
	return nil
}

type refundInput struct {
	AmountMinor int64  `json:"amountMinor" binding:"required,gt=0,lte=9007199254740991"`
	Currency    string `json:"currency" binding:"required,currency"`
	Reason      string `json:"reason" binding:"required,min=1,max=500"`
}

func (m *Module) recordRefund(c *gin.Context) error {
	paymentID, err := httpx.PathUUID(c, "paymentId", "payment")
	if err != nil {
		return err
	}
	key, err := idempotency.Key(c)
	if err != nil {
		return err
	}
	var in refundInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	fp := idempotency.Fingerprint(prop.ID, paymentID, in)
	var opID uuid.UUID
	var method string
	fresh := false
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		prior, err := idempotency.Begin(ctx, tx, p.TenantID, scopeRefund, key, fp)
		if err != nil {
			return err
		}
		if prior != nil {
			opID = prior.ResourceID
			return nil
		}
		opID, err = m.Payments.RequestRefund(ctx, tx, RefundRequest{TenantID: p.TenantID, PropertyID: prop.ID, PaymentID: paymentID,
			AmountMinor: in.AmountMinor, Currency: in.Currency, Reason: in.Reason, RequestedBy: &p.IdentityID,
			BusinessDate: prop.BusinessDate(m.Clock.Now())})
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT method FROM payment_operations WHERE id = $1`, opID).Scan(&method); err != nil {
			return err
		}
		fresh = true
		status := http.StatusCreated
		if IsAsync(method) {
			status = http.StatusAccepted
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "refund.requested", TargetType: "payment", TargetID: paymentID.String(), Reason: in.Reason, RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"refundId": opID, "amountMinor": in.AmountMinor}}); err != nil {
			return err
		}
		return idempotency.Complete(ctx, tx, p.TenantID, scopeRefund, key, status, "payment_operation", opID)
	})
	if err != nil {
		return err
	}
	if fresh && IsAsync(method) {
		m.processInline(c.Request.Context(), p.TenantID, opID)
	}
	return m.renderOperation(c, opID)
}

// operation loads the async view of a payment or refund operation of the property.
func (m *Module) operation(ctx context.Context, tx pgx.Tx, propertyID, opID uuid.UUID) (*AsyncOperation, error) {
	var kind, status string
	var failure *string
	err := tx.QueryRow(ctx, `SELECT kind, status, failure_code FROM payment_operations WHERE id = $1 AND property_id = $2`, opID, propertyID).
		Scan(&kind, &status, &failure)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("payment operation")
	}
	if err != nil {
		return nil, err
	}
	op := &AsyncOperation{OperationID: opID, StatusURL: statusURL(propertyID, opID), Status: status}
	if kind == "capture" {
		op.Result, err = loadPayment(ctx, tx, propertyID, opID)
	} else {
		op.Result, err = loadRefund(ctx, tx, propertyID, opID)
	}
	if status == "failed" {
		op.Error = declinedProblem(failure)
	}
	return op, err
}

func (m *Module) getOperation(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "operationId", "payment operation")
	if err != nil {
		return err
	}
	var op *AsyncOperation
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		op, err = m.operation(ctx, tx, auth.PropertyFrom(c).ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, op)
	return nil
}

// getPublicOperation reports only the status of an operation to the customer checkout. Operation
// IDs are unguessable UUIDv7 values and no amounts or guest data are returned.
func (m *Module) getPublicOperation(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "operationId", "payment operation")
	if err != nil {
		return err
	}
	var tenantID uuid.UUID
	err = m.DB.Unscoped(c.Request.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tenant_id FROM app_resolve_payment_operation($1)`, id).Scan(&tenantID)
	})
	if db.IsNoRows(err) {
		return httpx.NotFound("payment operation")
	}
	if err != nil {
		return err
	}
	out := AsyncOperation{OperationID: id, StatusURL: "/api/v1/public/payment-operations/" + id.String()}
	err = m.DB.InTenant(c.Request.Context(), db.Scope{TenantID: tenantID}, func(ctx context.Context, tx pgx.Tx) error {
		var failure *string
		if err := tx.QueryRow(ctx, `SELECT status, failure_code FROM payment_operations WHERE id = $1`, id).Scan(&out.Status, &failure); err != nil {
			return err
		}
		if out.Status == "failed" {
			out.Error = declinedProblem(failure)
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// ---- Invoices and receipts ----

func (m *Module) issueInvoice(c *gin.Context) error {
	folioID, err := httpx.PathUUID(c, "folioId", "folio")
	if err != nil {
		return err
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	var d *InvoiceDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var currency string
		err := tx.QueryRow(ctx, `SELECT currency FROM folios WHERE id = $1 AND property_id = $2 FOR UPDATE`, folioID, prop.ID).Scan(&currency)
		if db.IsNoRows(err) {
			return httpx.NotFound("folio")
		}
		if err != nil {
			return err
		}
		t, err := FolioTotals(ctx, tx, folioID)
		if err != nil {
			return err
		}
		type line struct {
			id, typ, cat, desc string
			bd                 time.Time
			amount             int64
		}
		rows, err := tx.Query(ctx, `SELECT id::text, entry_type, category, description, business_date, amount_minor FROM folio_entries
			WHERE folio_id = $1 AND entry_type IN ('charge', 'credit') ORDER BY business_date, posted_at, id`, folioID)
		if err != nil {
			return err
		}
		var lines []line
		for rows.Next() {
			var l line
			if err := rows.Scan(&l.id, &l.typ, &l.cat, &l.desc, &l.bd, &l.amount); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(lines) == 0 {
			return httpx.Conflict("NOTHING_TO_INVOICE", "the folio has no charges to invoice")
		}
		billTo := map[string]any{}
		var guestName string
		var guestEmail, bookingRef, footer *string
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(g.first_name || ' ' || g.last_name, ''), g.email, r.booking_reference, nullif(t.settings->>'invoiceFooterText', '')
			FROM folios f JOIN tenants t ON t.id = f.tenant_id
			LEFT JOIN reservations r ON r.id = f.reservation_id
			LEFT JOIN guests g ON g.id = coalesce(f.guest_id, r.primary_guest_id)
			WHERE f.id = $1`, folioID).Scan(&guestName, &guestEmail, &bookingRef, &footer); err != nil {
			return err
		}
		billTo["guestName"], billTo["guestEmail"], billTo["bookingReference"] = guestName, guestEmail, bookingRef
		// Numbering follows the policy in force at issue; the per-property sequence always continues
		// (it never resets), so numbers stay unique across numbering formats.
		now := m.Clock.Now()
		pol, err := policy.Resolve(ctx, tx, prop, now)
		if err != nil {
			return err
		}
		breakdown, err := InvoiceTaxBreakdown(ctx, tx, folioID, currency)
		if err != nil {
			return err
		}
		seq, err := NextDocumentNumber(ctx, tx, p.TenantID, prop.ID, "invoice")
		if err != nil {
			return err
		}
		number := policy.FormatInvoiceNumber(pol.Rules.Invoice, seq)
		numbering := InvoiceNumbering{Prefix: pol.Rules.Invoice.Prefix, MinDigits: pol.Rules.Invoice.MinDigits, Sequence: seq}
		id := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO invoices (tenant_id, property_id, id, folio_id, sequence, invoice_number, currency, charges_minor,
			credits_minor, tax_minor, total_minor, paid_minor, balance_minor, bill_to, footer_text, business_date, issued_by,
			policy_version_id, numbering, tax_breakdown)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`,
			p.TenantID, prop.ID, id, folioID, seq, number, currency, t.Charges, t.Credits, t.Tax, t.Due(),
			t.NetPaid(), t.Balance, billTo, footer, prop.BusinessDate(now), p.IdentityID, pol.ID, numbering, breakdown); err != nil {
			return err
		}
		for i, l := range lines {
			if _, err := tx.Exec(ctx, `INSERT INTO invoice_lines (tenant_id, property_id, invoice_id, id, line_no, entry_id, entry_type, category,
				description, business_date, amount_minor) VALUES ($1, $2, $3, $4, $5, $6::uuid, $7, $8, $9, $10, $11)`,
				p.TenantID, prop.ID, id, ids.New(), i+1, l.id, l.typ, l.cat, l.desc, l.bd, SignedAmount(l.typ, l.amount)); err != nil {
				return err
			}
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
			Action: "invoice.issued", TargetType: "invoice", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"folioId": folioID, "invoiceNumber": number, "policyVersionId": pol.ID}}); err != nil {
			return err
		}
		d, err = loadInvoice(ctx, tx, prop.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, d)
	return nil
}

func (m *Module) getInvoice(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "invoiceId", "invoice")
	if err != nil {
		return err
	}
	var d *InvoiceDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		d, err = loadInvoice(ctx, tx, auth.PropertyFrom(c).ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, d)
	return nil
}

func (m *Module) listInvoices(c *gin.Context) error {
	folioID, err := httpx.QueryUUID(c, "folioId")
	if err != nil {
		return err
	}
	var items []InvoiceSummary
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, invoiceSummarySelect+` WHERE i.property_id = $1 AND ($2::uuid IS NULL OR i.folio_id = $2)
			ORDER BY i.sequence DESC LIMIT 500`, auth.PropertyFrom(c).ID, folioID)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, scanInvoiceSummary)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, 500, func(InvoiceSummary) any { return nil }))
	return nil
}

func (m *Module) getReceipt(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "receiptId", "receipt")
	if err != nil {
		return err
	}
	var d *ReceiptDetail
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		d, err = loadReceipt(ctx, tx, auth.PropertyFrom(c).ID, id)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, d)
	return nil
}
