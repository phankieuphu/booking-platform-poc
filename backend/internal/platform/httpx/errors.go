// Package httpx centralises HTTP concerns: problem+json errors, request binding and validation,
// request IDs, structured logging, and cursor pagination.
package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
)

// Stable error codes. Clients branch on these, never on detail text.
const (
	CodeValidation          = "validation_failed"
	CodeMalformedJSON       = "malformed_request"
	CodeUnauthenticated     = "unauthenticated"
	CodeCSRF                = "csrf_token_invalid"
	CodeForbidden           = "forbidden"
	CodeNotFound            = "not_found"
	CodeConflict            = "conflict"
	CodeInventory           = "inventory_unavailable"
	CodeHoldExpired         = "hold_expired"
	CodeInvalidTransition   = "invalid_state_transition"
	CodeBusinessDate        = "business_date_rule"
	CodeIdempotencyRequired = "idempotency_key_required"
	CodeIdempotencyReused   = "idempotency_key_reused"
	CodeInsufficientStock   = "insufficient_stock"
	CodeRefundExceeds       = "refund_exceeds_captured"
	CodeCreditExceeds       = "credit_exceeds_charge"
	CodeRoomBlocked         = "room_block_conflict"
	CodeDuplicate           = "duplicate"
	CodeRateLimited         = "rate_limited"
	CodePaymentDeclined     = "payment_declined"
	CodeUnavailable         = "service_unavailable"
	CodeInternal            = "internal_error"
)

// FieldError describes one invalid input field. Field uses the JSON path, e.g. "lines[0].quantity".
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error is an application error rendered as application/problem+json.
type Error struct {
	Status int
	Code   string
	Detail string
	Fields []FieldError
	Extra  map[string]any
}

func (e *Error) Error() string { return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Detail) }

// With attaches an extra problem member (e.g. the current hold expiry or a refreshed quote).
func (e *Error) With(key string, v any) *Error {
	if e.Extra == nil {
		e.Extra = map[string]any{}
	}
	e.Extra[key] = v
	return e
}

// NewError builds an *Error.
func NewError(status int, code, detail string) *Error {
	return &Error{Status: status, Code: code, Detail: detail}
}

func NotFound(what string) *Error {
	return NewError(http.StatusNotFound, CodeNotFound, what+" not found")
}
func Forbidden(detail string) *Error { return NewError(http.StatusForbidden, CodeForbidden, detail) }
func Unauthenticated() *Error {
	return NewError(http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
}
func Conflict(code, detail string) *Error { return NewError(http.StatusConflict, code, detail) }

// Invalid returns a 422 with field errors.
func Invalid(fields ...FieldError) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: CodeValidation, Detail: "one or more fields are invalid", Fields: fields}
}

// Field is shorthand for building a FieldError.
func Field(field, code, msg string) FieldError {
	return FieldError{Field: field, Code: code, Message: msg}
}

// Problem is the wire representation.
type Problem struct {
	Type        string       `json:"type"`
	Title       string       `json:"title"`
	Status      int          `json:"status"`
	Code        string       `json:"code"`
	Detail      string       `json:"detail"`
	RequestID   string       `json:"requestId"`
	FieldErrors []FieldError `json:"fieldErrors,omitempty"`
}

// Fail renders err as problem+json and aborts the request. Unknown errors become 500s and are
// logged with the request ID; database constraint errors are mapped to their HTTP meaning.
func Fail(c *gin.Context, err error) {
	var ae *Error
	if !errors.As(err, &ae) {
		ae = mapDBError(err)
	}
	if ae == nil {
		slog.ErrorContext(c.Request.Context(), "unhandled error", "err", err, "requestId", RequestID(c),
			"path", c.FullPath())
		ae = NewError(http.StatusInternalServerError, CodeInternal, "an unexpected error occurred")
	}
	body := gin.H{
		"type":      "https://hotel-saas.example/problems/" + ae.Code,
		"title":     http.StatusText(ae.Status),
		"status":    ae.Status,
		"code":      ae.Code,
		"detail":    ae.Detail,
		"requestId": RequestID(c),
	}
	if len(ae.Fields) > 0 {
		body["fieldErrors"] = ae.Fields
	}
	for k, v := range ae.Extra {
		body[k] = v
	}
	c.Header("Content-Type", "application/problem+json")
	c.AbortWithStatusJSON(ae.Status, body)
}

func mapDBError(err error) *Error {
	code, constraint := db.PgCode(err)
	switch code {
	case "23P01":
		if constraint == "room_blocks_no_overlap" {
			return Conflict(CodeRoomBlocked, "the room already has a block for those dates")
		}
		return Conflict(CodeInventory, "the requested room is no longer available for those dates")
	case "23505":
		return Conflict(CodeDuplicate, "a record with the same unique value already exists")
	case "23514":
		if constraint == "stock_balances_nonnegative" {
			return Conflict(CodeInsufficientStock, "insufficient stock for this movement")
		}
		return Invalid(FieldError{Field: "", Code: "constraint", Message: "value violates a data rule (" + constraint + ")"})
	case "23503":
		// Foreign records outside the caller's tenant or property look the same as missing ones.
		return NotFound("referenced record")
	case "42501":
		return NotFound("record")
	case "55P03", "57014":
		return NewError(http.StatusServiceUnavailable, CodeUnavailable, "the system is busy, please retry")
	}
	return nil
}

// Handle adapts an error-returning handler to gin, rendering errors as problems.
func Handle(fn func(c *gin.Context) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := fn(c); err != nil {
			Fail(c, err)
		}
	}
}
