// Package idempotency stores Idempotency-Key results in the same transaction as the operation.
//
// Begin claims (scope, key) by inserting a placeholder row. A concurrent request with the same key
// blocks on the unique index until the first transaction finishes, then sees the committed result
// and replays it. A retry whose payload differs from the original gets 409.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Header is the request header carrying the key.
const Header = "Idempotency-Key"

var keyRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,200}$`)

// Key reads and validates the Idempotency-Key header.
func Key(c *gin.Context) (string, error) {
	k := c.GetHeader(Header)
	if k == "" {
		return "", httpx.NewError(http.StatusBadRequest, httpx.CodeIdempotencyRequired, "the Idempotency-Key header is required for this operation")
	}
	if !keyRe.MatchString(k) {
		return "", httpx.Invalid(httpx.Field(Header, "format", "must be 8-200 characters of letters, digits, '.', '_', ':' or '-'"))
	}
	return k, nil
}

// Fingerprint hashes the canonical JSON encoding of the validated request plus any path context.
func Fingerprint(parts ...any) []byte {
	raw, _ := json.Marshal(parts)
	h := sha256.Sum256(raw)
	return h[:]
}

// Prior is a previously completed result for the same key.
type Prior struct {
	Status       int
	ResourceType string
	ResourceID   uuid.UUID
}

// Begin claims the key. It returns a non-nil Prior when the key was already used with the same
// fingerprint, and a 409 error when it was used with a different payload.
func Begin(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, scope, key string, fingerprint []byte) (*Prior, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO idempotency_records (tenant_id, id, scope, key, fingerprint, response_status, resource_type, resource_id)
		VALUES ($1, $2, $3, $4, $5, 0, '', '00000000-0000-0000-0000-000000000000')
		ON CONFLICT (tenant_id, scope, key) DO NOTHING`, tenantID, ids.New(), scope, key, fingerprint)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 1 {
		return nil, nil
	}
	var p Prior
	var fp []byte
	if err := tx.QueryRow(ctx, `SELECT fingerprint, response_status, resource_type, resource_id FROM idempotency_records
		WHERE tenant_id = $1 AND scope = $2 AND key = $3`, tenantID, scope, key).Scan(&fp, &p.Status, &p.ResourceType, &p.ResourceID); err != nil {
		return nil, err
	}
	if string(fp) != string(fingerprint) {
		return nil, httpx.Conflict(httpx.CodeIdempotencyReused, "this Idempotency-Key was already used with a different request")
	}
	return &p, nil
}

// Complete records the outcome for the claimed key.
func Complete(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, scope, key string, status int, resourceType string, resourceID uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE idempotency_records SET response_status = $4, resource_type = $5, resource_id = $6
		WHERE tenant_id = $1 AND scope = $2 AND key = $3`, tenantID, scope, key, status, resourceType, resourceID)
	return err
}
