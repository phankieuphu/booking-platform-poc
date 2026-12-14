package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/outbox"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/clock"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Payment methods.
const (
	MethodCash         = "cash"
	MethodCardTerminal = "card_terminal"
	MethodBankTransfer = "bank_transfer"
	MethodSimulated    = "simulated_online"
)

// Payments coordinates payment operations. Posting happens under the folio row lock; provider
// calls happen outside database transactions and are keyed by a stable provider operation ID.
type Payments struct {
	DB       *db.DB
	Provider Provider
	Clock    clock.Clock
}

// CaptureRequest describes a payment to collect.
type CaptureRequest struct {
	TenantID     uuid.UUID
	PropertyID   uuid.UUID
	FolioID      uuid.UUID
	AmountMinor  int64
	Currency     string
	Method       string
	Purpose      string // deposit | payment
	Token        string // simulator token for simulated online payments
	Note         string
	RequestedBy  *uuid.UUID
	BusinessDate time.Time
}

// IsAsync reports whether a method completes through the provider (202) rather than immediately.
func IsAsync(method string) bool { return method == MethodSimulated }

// RequestCapture creates a payment operation inside the caller's transaction. Manual tenders
// (cash, bank transfer) are posted immediately. Card payments are created pending with an outbox
// event; the caller should invoke Process after commit, and the worker reconciles if it cannot.
func (p *Payments) RequestCapture(ctx context.Context, tx pgx.Tx, r CaptureRequest) (uuid.UUID, error) {
	currency, _, err := LockFolio(ctx, tx, r.FolioID)
	if err != nil {
		if db.IsNoRows(err) {
			return uuid.Nil, httpx.NotFound("folio")
		}
		return uuid.Nil, err
	}
	if currency != r.Currency {
		return uuid.Nil, httpx.Invalid(httpx.Field("amount.currency", "currency_mismatch", "must match the folio currency "+currency))
	}
	id := ids.New()
	provider, status := "manual", "succeeded"
	var token *string
	if IsAsync(r.Method) {
		provider, status = "simulator", "pending"
		t := r.Token
		if t == "" {
			t = TokenApprove
		}
		token = &t
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider,
		  provider_operation_id, simulator_token, purpose, note, requested_by, business_date, completed_at)
		VALUES ($1, $2, $3, $4, 'capture', $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, CASE WHEN $6 = 'succeeded' THEN now() END)`,
		r.TenantID, r.PropertyID, id, r.FolioID, r.Method, status, r.AmountMinor, r.Currency, provider,
		"op_"+id.String(), token, r.Purpose, nilIfBlank(r.Note), r.RequestedBy, r.BusinessDate); err != nil {
		return uuid.Nil, err
	}
	if status == "succeeded" {
		return id, p.postSucceeded(ctx, tx, id)
	}
	_, err = outbox.Enqueue(ctx, tx, r.TenantID, outbox.PaymentCaptureRequested, "payment_operation", id, map[string]any{"operationId": id})
	return id, err
}

// RefundRequest describes a refund of a captured payment.
type RefundRequest struct {
	TenantID     uuid.UUID
	PropertyID   uuid.UUID
	PaymentID    uuid.UUID
	AmountMinor  int64
	Currency     string
	Reason       string
	RequestedBy  *uuid.UUID
	BusinessDate time.Time
}

// RequestRefund creates a refund operation against a captured payment. The original payment row is
// locked and pending plus succeeded refunds are capped at the captured amount.
func (p *Payments) RequestRefund(ctx context.Context, tx pgx.Tx, r RefundRequest) (uuid.UUID, error) {
	var folioID uuid.UUID
	var method, status, currency string
	var captured int64
	err := tx.QueryRow(ctx, `SELECT folio_id, method, status, currency, amount_minor FROM payment_operations
		WHERE id = $1 AND property_id = $2 AND kind = 'capture' FOR UPDATE`, r.PaymentID, r.PropertyID).
		Scan(&folioID, &method, &status, &currency, &captured)
	if err != nil {
		if db.IsNoRows(err) {
			return uuid.Nil, httpx.NotFound("payment")
		}
		return uuid.Nil, err
	}
	if status != "succeeded" {
		return uuid.Nil, httpx.Conflict(httpx.CodeInvalidTransition, "only captured payments can be refunded")
	}
	if currency != r.Currency {
		return uuid.Nil, httpx.Invalid(httpx.Field("amount.currency", "currency_mismatch", "must match the payment currency "+currency))
	}
	var refunded int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_minor), 0) FROM payment_operations
		WHERE original_payment_id = $1 AND kind = 'refund' AND status IN ('pending', 'succeeded')`, r.PaymentID).Scan(&refunded); err != nil {
		return uuid.Nil, err
	}
	if refunded+r.AmountMinor > captured {
		return uuid.Nil, httpx.Conflict(httpx.CodeRefundExceeds,
			fmt.Sprintf("refund exceeds the refundable amount (%d of %d already refunded or pending)", refunded, captured)).
			With("refundableMinor", captured-refunded)
	}
	if _, _, err := LockFolio(ctx, tx, folioID); err != nil {
		return uuid.Nil, err
	}
	id := ids.New()
	provider, opStatus := "manual", "succeeded"
	if IsAsync(method) {
		provider, opStatus = "simulator", "pending"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payment_operations (tenant_id, property_id, id, folio_id, kind, method, status, amount_minor, currency, provider,
		  provider_operation_id, original_payment_id, purpose, reason, requested_by, business_date, completed_at)
		VALUES ($1, $2, $3, $4, 'refund', $5, $6, $7, $8, $9, $10, $11, 'refund', $12, $13, $14, CASE WHEN $6 = 'succeeded' THEN now() END)`,
		r.TenantID, r.PropertyID, id, folioID, method, opStatus, r.AmountMinor, currency, provider, "op_"+id.String(),
		r.PaymentID, r.Reason, r.RequestedBy, r.BusinessDate); err != nil {
		return uuid.Nil, err
	}
	if opStatus == "succeeded" {
		return id, p.postSucceeded(ctx, tx, id)
	}
	_, err = outbox.Enqueue(ctx, tx, r.TenantID, outbox.RefundRequested, "payment_operation", id, map[string]any{"operationId": id})
	return id, err
}

// postSucceeded posts the folio entry and receipt for a succeeded operation (caller holds locks).
func (p *Payments) postSucceeded(ctx context.Context, tx pgx.Tx, opID uuid.UUID) error {
	var tenantID, propertyID, folioID uuid.UUID
	var kind, method, currency string
	var amount int64
	var businessDate time.Time
	var requestedBy, originalID *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT tenant_id, property_id, folio_id, kind, method, currency, amount_minor, business_date, requested_by, original_payment_id
		FROM payment_operations WHERE id = $1`, opID).
		Scan(&tenantID, &propertyID, &folioID, &kind, &method, &currency, &amount, &businessDate, &requestedBy, &originalID); err != nil {
		return err
	}
	entryType, receiptKind, desc := EntryPayment, "payment", "Payment ("+method+")"
	if kind == "refund" {
		entryType, receiptKind, desc = EntryRefund, "refund", "Refund ("+method+")"
	}
	if _, err := Post(ctx, tx, Entry{TenantID: tenantID, PropertyID: propertyID, FolioID: folioID, Type: entryType, Category: CatPayment,
		PaymentOperationID: &opID, AmountMinor: amount, Currency: currency, BusinessDate: businessDate, Description: desc,
		PostedBy: requestedBy}); err != nil {
		return err
	}
	seq, err := NextDocumentNumber(ctx, tx, tenantID, propertyID, "receipt")
	if err != nil {
		return err
	}
	receiptID := ids.New()
	paymentID := opID
	if originalID != nil {
		paymentID = *originalID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO receipts (tenant_id, property_id, id, receipt_number, folio_id, payment_operation_id, payment_id, kind, method, amount_minor, currency)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, tenantID, propertyID, receiptID, fmt.Sprintf("RCT-%06d", seq), folioID, opID,
		paymentID, receiptKind, method, amount, currency); err != nil {
		return err
	}
	if err := RefreshReservationPaymentStatus(ctx, tx, folioID); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, tenantID, outbox.ReceiptIssued, "receipt", receiptID, map[string]any{"receiptId": receiptID, "operationId": opID})
	return err
}

// Process drives a pending operation to completion with the provider. It is safe to call any
// number of times, concurrently, from the API and the worker: the provider call is idempotent on the
// operation ID and posting happens once under the operation row lock.
func (p *Payments) Process(ctx context.Context, tenantID, opID uuid.UUID) error {
	scope := db.Scope{TenantID: tenantID}
	var kind, status, providerOpID, currency string
	var token, originalRef *string
	var amount int64
	err := p.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT o.kind, o.status, o.provider_operation_id, o.currency, o.simulator_token, orig.provider_reference, o.amount_minor
			FROM payment_operations o LEFT JOIN payment_operations orig ON orig.id = o.original_payment_id
			WHERE o.id = $1`, opID).Scan(&kind, &status, &providerOpID, &currency, &token, &originalRef, &amount)
	})
	if err != nil || status != "pending" {
		return err
	}
	var res ProviderResult
	if kind == "capture" {
		t := TokenApprove
		if token != nil {
			t = *token
		}
		res, err = p.Provider.Capture(ctx, providerOpID, amount, currency, t)
	} else {
		ref := ""
		if originalRef != nil {
			ref = *originalRef
		}
		res, err = p.Provider.Refund(ctx, providerOpID, ref, amount, currency)
	}
	if err != nil {
		if errors.Is(err, ErrProviderUnavailable) {
			_ = p.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE payment_operations SET attempts = attempts + 1 WHERE id = $1`, opID)
				return err
			})
		}
		return err
	}
	return p.DB.InTenant(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		var folioID uuid.UUID
		var current string
		if err := tx.QueryRow(ctx, `SELECT folio_id, status FROM payment_operations WHERE id = $1 FOR UPDATE`, opID).Scan(&folioID, &current); err != nil {
			return err
		}
		if current != "pending" {
			return nil // another process finished it first
		}
		if _, _, err := LockFolio(ctx, tx, folioID); err != nil {
			return err
		}
		if !res.Succeeded {
			_, err := tx.Exec(ctx, `UPDATE payment_operations SET status = 'failed', failure_code = $2, provider_reference = $3,
				attempts = attempts + 1, completed_at = now() WHERE id = $1`, opID, res.FailureCode, res.Reference)
			if err == nil {
				slog.InfoContext(ctx, "payment operation failed", "operationId", opID, "code", res.FailureCode)
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_operations SET status = 'succeeded', provider_reference = $2, attempts = attempts + 1,
			completed_at = now() WHERE id = $1`, opID, res.Reference); err != nil {
			return err
		}
		return p.postSucceeded(ctx, tx, opID)
	})
}

func nilIfBlank(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
