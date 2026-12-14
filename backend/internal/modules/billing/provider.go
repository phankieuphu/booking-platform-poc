package billing

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// ProviderResult is the provider's answer for an operation.
type ProviderResult struct {
	Succeeded   bool
	Reference   string
	FailureCode string
}

// ErrProviderUnavailable is a transient failure; the operation stays pending and is retried.
var ErrProviderUnavailable = errors.New("payment provider unavailable")

// Provider is the payment gateway port. Implementations must be idempotent on operationID: the
// platform sends the same ID on every retry and must get the original outcome back.
type Provider interface {
	Capture(ctx context.Context, operationID string, amountMinor int64, currency, token string) (ProviderResult, error)
	Refund(ctx context.Context, operationID, originalReference string, amountMinor int64, currency string) (ProviderResult, error)
}

// Simulator tokens (portal contract).
const (
	TokenApprove      = "sim_approve"       // captured synchronously
	TokenDecline      = "sim_decline"       // declined with card_declined
	TokenAsyncApprove = "sim_async_approve" // provider reports processing first; completes on a later call
	TokenTimeout      = "sim_timeout"       // first call fails transiently (timeout); a retry succeeds
	TokenAsyncDecline = "sim_async_decline" // provider reports processing first; a later call declines
)

// ErrProviderPending means the provider accepted the operation but has no final result yet.
var ErrProviderPending = errors.New("payment provider result pending")

// Simulator is a deterministic provider backed by its own ledger table, standing in for an
// external gateway. It is idempotent per operation ID across processes.
type Simulator struct{ DB *db.DB }

// ValidToken reports whether a simulator token is recognised.
func ValidToken(t string) bool {
	return t == TokenApprove || t == TokenDecline || t == TokenAsyncApprove || t == TokenTimeout || t == TokenAsyncDecline
}

func (s *Simulator) call(ctx context.Context, operationID, kind string, amount int64, currency, token string) (ProviderResult, error) {
	var status, ref string
	var calls int
	err := s.DB.Unscoped(ctx, func(ctx context.Context, tx pgx.Tx) error {
		initial := "succeeded"
		switch token {
		case TokenDecline:
			initial = "declined"
		case TokenTimeout:
			initial = "error"
		case TokenAsyncApprove, TokenAsyncDecline:
			initial = "processing"
		}
		return tx.QueryRow(ctx, `
			INSERT INTO simulator_operations (provider_operation_id, kind, amount_minor, currency, token, status, provider_reference)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (provider_operation_id) DO UPDATE SET
			  call_count = simulator_operations.call_count + 1,
			  status = CASE
			    WHEN simulator_operations.status = 'processing' AND simulator_operations.token = 'sim_async_decline' THEN 'declined'
			    WHEN simulator_operations.status IN ('error', 'processing') THEN 'succeeded'
			    ELSE simulator_operations.status END,
			  updated_at = now()
			RETURNING status, provider_reference, call_count`,
			operationID, kind, amount, currency, token, initial, "sim_"+strings.ReplaceAll(ids.New().String(), "-", "")[:20]).
			Scan(&status, &ref, &calls)
	})
	if err != nil {
		return ProviderResult{}, err
	}
	switch status {
	case "succeeded":
		return ProviderResult{Succeeded: true, Reference: ref}, nil
	case "declined":
		return ProviderResult{Reference: ref, FailureCode: "card_declined"}, nil
	case "processing":
		return ProviderResult{}, ErrProviderPending
	default:
		return ProviderResult{}, ErrProviderUnavailable
	}
}

// Capture charges a simulated card.
func (s *Simulator) Capture(ctx context.Context, operationID string, amount int64, currency, token string) (ProviderResult, error) {
	return s.call(ctx, operationID, "capture", amount, currency, token)
}

// Refund refunds a simulated capture. Simulated refunds always succeed.
func (s *Simulator) Refund(ctx context.Context, operationID, _ string, amount int64, currency string) (ProviderResult, error) {
	return s.call(ctx, operationID, "refund", amount, currency, TokenApprove)
}
