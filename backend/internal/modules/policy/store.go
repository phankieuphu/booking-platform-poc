package policy

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
)

// Version statuses.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
)

// Version is a policy version. Rules are the effective rules: for the legacy version they are built
// from the live property settings (LegacyRules), exactly as POC code read them.
type Version struct {
	ID               uuid.UUID
	PropertyID       uuid.UUID
	VersionNo        *int
	Status           string
	Legacy           bool
	Rules            Rules
	Revision         int
	BasedOn          *uuid.UUID
	EffectiveFrom    *time.Time
	PublishedAt      *time.Time
	PublishedBy      *uuid.UUID
	PublishReason    *string
	SignOffReference *string
	CreatedBy        *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

const versionCols = `id, property_id, version_no, status, is_legacy, rules, revision, based_on_version_id, effective_from,
	published_at, published_by, publish_reason, sign_off_reference, created_by, created_at, updated_at`

func scanVersion(row pgx.Row, prop *auth.Property) (*Version, error) {
	var v Version
	var raw json.RawMessage
	if err := row.Scan(&v.ID, &v.PropertyID, &v.VersionNo, &v.Status, &v.Legacy, &raw, &v.Revision, &v.BasedOn, &v.EffectiveFrom,
		&v.PublishedAt, &v.PublishedBy, &v.PublishReason, &v.SignOffReference, &v.CreatedBy, &v.CreatedAt, &v.UpdatedAt); err != nil {
		return nil, err
	}
	if v.Legacy {
		v.Rules = LegacyRules(prop)
	} else if err := json.Unmarshal(raw, &v.Rules); err != nil {
		return nil, err
	}
	return &v, nil
}

// LoadVersion reads one version of the property (404 when it belongs to another property).
func LoadVersion(ctx context.Context, tx pgx.Tx, prop *auth.Property, id uuid.UUID) (*Version, error) {
	v, err := scanVersion(tx.QueryRow(ctx, `SELECT `+versionCols+` FROM policy_versions WHERE id = $1 AND property_id = $2`, id, prop.ID), prop)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("policy version")
	}
	return v, err
}

// Enabled reports whether non-legacy policies are activated for the property.
func Enabled(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID) (bool, error) {
	var on bool
	err := tx.QueryRow(ctx, `SELECT enabled FROM property_policy_settings WHERE property_id = $1`, propertyID).Scan(&on)
	if db.IsNoRows(err) {
		return false, nil
	}
	return on, err
}

// Legacy returns the property's legacy baseline version.
func Legacy(ctx context.Context, tx pgx.Tx, prop *auth.Property) (*Version, error) {
	return scanVersion(tx.QueryRow(ctx, `SELECT `+versionCols+` FROM policy_versions WHERE property_id = $1 AND is_legacy`, prop.ID), prop)
}

// Latest returns the latest published version in effect at instant at, ignoring activation.
func Latest(ctx context.Context, tx pgx.Tx, prop *auth.Property, at time.Time) (*Version, error) {
	return scanVersion(tx.QueryRow(ctx, `SELECT `+versionCols+` FROM policy_versions
		WHERE property_id = $1 AND status = 'published' AND effective_from <= $2
		ORDER BY effective_from DESC LIMIT 1`, prop.ID, at), prop)
}

// Resolve returns the version that applies to a new quote, booking, or document at instant at:
// the legacy baseline while the property's activation is off, otherwise the latest published
// version with effective_from <= at.
func Resolve(ctx context.Context, tx pgx.Tx, prop *auth.Property, at time.Time) (*Version, error) {
	on, err := Enabled(ctx, tx, prop.ID)
	if err != nil {
		return nil, err
	}
	if !on {
		return Legacy(ctx, tx, prop)
	}
	return Latest(ctx, tx, prop, at)
}

// PinnedRules loads the effective rules of a pinned version (the legacy version reads live settings).
func PinnedRules(ctx context.Context, tx pgx.Tx, prop *auth.Property, versionID uuid.UUID) (*Version, error) {
	return LoadVersion(ctx, tx, prop, versionID)
}

// lockSettings takes the per-property lock that serialises publication and activation changes.
func lockSettings(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID) (bool, error) {
	var on bool
	err := tx.QueryRow(ctx, `SELECT enabled FROM property_policy_settings WHERE property_id = $1 FOR UPDATE`, propertyID).Scan(&on)
	if db.IsNoRows(err) {
		return false, httpx.NotFound("property policy settings")
	}
	return on, err
}
