package policy

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/audit"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/db"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
)

// Problem codes specific to policy operations.
const (
	CodeStaleRevision     = "STALE_REVISION"
	CodeDraftExists       = "POLICY_DRAFT_EXISTS"
	CodeNotDraft          = "POLICY_NOT_DRAFT"
	CodeEffectiveConflict = "POLICY_EFFECTIVE_CONFLICT"
)

// Module wires policy endpoints.
type Module struct{ app.Deps }

// Routes registers the property-scoped policy endpoints. Every route runs behind PropertyScope, so
// the caller must be assigned to the property (or hold properties.all); permissions are per route.
func (m *Module) Routes(prop *gin.RouterGroup) {
	h := httpx.Handle
	read := auth.Require(auth.PermPoliciesRead)
	write := auth.Require(auth.PermPoliciesWrite)
	publish := auth.Require(auth.PermPoliciesPublish)
	prop.GET("/policies", read, h(m.overview))
	prop.GET("/policies/history", read, h(m.history))
	prop.GET("/policies/versions/:versionId", read, h(m.getVersion))
	prop.POST("/policies/drafts", write, h(m.createDraft))
	prop.PATCH("/policies/drafts/:versionId", write, h(m.updateDraft))
	prop.DELETE("/policies/drafts/:versionId", write, h(m.discardDraft))
	prop.POST("/policies/drafts/:versionId/preview", write, h(m.preview))
	prop.POST("/policies/drafts/:versionId/publish", publish, h(m.publish))
	prop.PUT("/policies/activation", publish, h(m.setActivation))
}

// ---- Views ----

// VersionView is the PolicyVersion representation.
type VersionView struct {
	PolicyVersionID  uuid.UUID  `json:"policyVersionId"`
	PropertyID       uuid.UUID  `json:"propertyId"`
	VersionNo        *int       `json:"versionNo"`
	Status           string     `json:"status"`
	State            string     `json:"state"`
	IsLegacy         bool       `json:"isLegacy"`
	Rules            Rules      `json:"rules"`
	Revision         int        `json:"revision"`
	BasedOnVersionID *uuid.UUID `json:"basedOnVersionId"`
	EffectiveFrom    *time.Time `json:"effectiveFrom"`
	EffectiveDate    *string    `json:"effectiveDate"`
	PublishedAt      *time.Time `json:"publishedAt"`
	PublishedBy      *string    `json:"publishedBy"`
	PublishReason    *string    `json:"publishReason"`
	SignOffReference *string    `json:"signOffReference"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

// Version states relative to now (independent of activation).
const (
	StateDraft      = "draft"
	StateScheduled  = "scheduled"
	StateCurrent    = "current"
	StateSuperseded = "superseded"
)

func (m *Module) view(ctx context.Context, tx pgx.Tx, prop *auth.Property, v *Version, currentID uuid.UUID, now time.Time) (VersionView, error) {
	out := VersionView{PolicyVersionID: v.ID, PropertyID: v.PropertyID, VersionNo: v.VersionNo, Status: v.Status, IsLegacy: v.Legacy,
		Rules: v.Rules, Revision: v.Revision, BasedOnVersionID: v.BasedOn, EffectiveFrom: v.EffectiveFrom, PublishedAt: v.PublishedAt,
		PublishReason: v.PublishReason, SignOffReference: v.SignOffReference, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
	out.EffectiveFrom, out.PublishedAt = utcPtr(out.EffectiveFrom), utcPtr(out.PublishedAt)
	out.CreatedAt, out.UpdatedAt = out.CreatedAt.UTC(), out.UpdatedAt.UTC()
	switch {
	case v.Status == StatusDraft:
		out.State = StateDraft
	case v.ID == currentID:
		out.State = StateCurrent
	case v.EffectiveFrom != nil && v.EffectiveFrom.After(now):
		out.State = StateScheduled
	default:
		out.State = StateSuperseded
	}
	if v.EffectiveFrom != nil && !v.Legacy {
		d := dates.Format(prop.BusinessDate(*v.EffectiveFrom))
		out.EffectiveDate = &d
	}
	if v.PublishedBy != nil {
		var email string
		if err := tx.QueryRow(ctx, `SELECT email FROM identities WHERE id = $1`, *v.PublishedBy).Scan(&email); err == nil {
			out.PublishedBy = &email
		}
	}
	return out, nil
}

// Activation is the per-property activation switch.
type Activation struct {
	Enabled   bool      `json:"enabled"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy *string   `json:"updatedBy"`
}

// Overview is the PolicyOverview representation.
type Overview struct {
	PropertyID      uuid.UUID     `json:"propertyId"`
	TimeZone        string        `json:"timeZone"`
	Activation      Activation    `json:"activation"`
	AppliesToNew    VersionView   `json:"appliesToNewBookings"`
	Current         VersionView   `json:"current"`
	Scheduled       []VersionView `json:"scheduled"`
	Draft           *VersionView  `json:"draft"`
	LegacyVersionID uuid.UUID     `json:"legacyVersionId"`
	EvaluatedAt     time.Time     `json:"evaluatedAt"`
}

func (m *Module) inTx(c *gin.Context, fn db.TxFunc) error {
	return m.DB.InTenant(c.Request.Context(), auth.FromContext(c).Scope(), fn)
}

func (m *Module) overview(c *gin.Context) error {
	prop := auth.PropertyFrom(c)
	now := m.Clock.Now()
	var out Overview
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		o, err := m.loadOverview(ctx, tx, prop, now)
		if err == nil {
			out = *o
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

func (m *Module) loadOverview(ctx context.Context, tx pgx.Tx, prop *auth.Property, now time.Time) (*Overview, error) {
	out := &Overview{PropertyID: prop.ID, TimeZone: prop.Timezone, Scheduled: []VersionView{}, EvaluatedAt: now}
	if err := tx.QueryRow(ctx, `SELECT s.enabled, s.updated_at, i.email FROM property_policy_settings s
		LEFT JOIN identities i ON i.id = s.updated_by WHERE s.property_id = $1`, prop.ID).
		Scan(&out.Activation.Enabled, &out.Activation.UpdatedAt, &out.Activation.UpdatedBy); err != nil {
		return nil, err
	}
	out.Activation.UpdatedAt = out.Activation.UpdatedAt.UTC()
	current, err := Latest(ctx, tx, prop, now)
	if err != nil {
		return nil, err
	}
	applies, err := Resolve(ctx, tx, prop, now)
	if err != nil {
		return nil, err
	}
	legacy, err := Legacy(ctx, tx, prop)
	if err != nil {
		return nil, err
	}
	out.LegacyVersionID = legacy.ID
	if out.Current, err = m.view(ctx, tx, prop, current, current.ID, now); err != nil {
		return nil, err
	}
	if out.AppliesToNew, err = m.view(ctx, tx, prop, applies, current.ID, now); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+versionCols+` FROM policy_versions
		WHERE property_id = $1 AND (status = 'draft' OR effective_from > $2) ORDER BY effective_from NULLS LAST, id`, prop.ID, now)
	if err != nil {
		return nil, err
	}
	var list []*Version
	for rows.Next() {
		v, err := scanVersion(rows, prop)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, v := range list {
		vv, err := m.view(ctx, tx, prop, v, current.ID, now)
		if err != nil {
			return nil, err
		}
		if v.Status == StatusDraft {
			out.Draft = &vv
		} else {
			out.Scheduled = append(out.Scheduled, vv)
		}
	}
	return out, nil
}

func (m *Module) getVersion(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "versionId", "policy version")
	if err != nil {
		return err
	}
	prop, now := auth.PropertyFrom(c), m.Clock.Now()
	var out VersionView
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		v, err := LoadVersion(ctx, tx, prop, id)
		if err != nil {
			return err
		}
		current, err := Latest(ctx, tx, prop, now)
		if err != nil {
			return err
		}
		out, err = m.view(ctx, tx, prop, v, current.ID, now)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// ---- Drafts ----

type createDraftInput struct {
	BasedOnVersionID *uuid.UUID `json:"basedOnVersionId"`
	Rules            *Rules     `json:"rules"`
}

func (m *Module) createDraft(c *gin.Context) error {
	var in createDraftInput
	if c.Request.ContentLength != 0 {
		if err := httpx.BindJSON(c, &in); err != nil {
			return err
		}
	}
	p, prop, now := auth.FromContext(c), auth.PropertyFrom(c), m.Clock.Now()
	var out VersionView
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		var base *Version
		var err error
		if in.BasedOnVersionID != nil {
			if base, err = LoadVersion(ctx, tx, prop, *in.BasedOnVersionID); err != nil {
				if e, ok := err.(*httpx.Error); ok && e.Status == http.StatusNotFound {
					return httpx.Invalid(httpx.Field("basedOnVersionId", "not_found", "policy version not found"))
				}
				return err
			}
			if base.Status != StatusPublished {
				return httpx.Invalid(httpx.Field("basedOnVersionId", "not_published", "a draft can only be based on a published version"))
			}
		} else if base, err = Latest(ctx, tx, prop, now); err != nil {
			return err
		}
		rules := base.Rules
		if in.Rules != nil {
			rules = *in.Rules
		}
		if err := rules.Validate(); err != nil {
			return err
		}
		var existing uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM policy_versions WHERE property_id = $1 AND status = 'draft'`, prop.ID).Scan(&existing)
		if err == nil {
			return httpx.Conflict(CodeDraftExists, "the property already has a policy draft; edit or discard it").With("draftVersionId", existing)
		}
		if !db.IsNoRows(err) {
			return err
		}
		id := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO policy_versions (tenant_id, property_id, id, status, rules, based_on_version_id, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, 'draft', $4, $5, $6, $7, $7)`, p.TenantID, prop.ID, id, rules, base.ID, p.IdentityID, now); err != nil {
			if db.IsUniqueViolation(err, "policy_versions_one_draft_idx") {
				return httpx.Conflict(CodeDraftExists, "the property already has a policy draft; edit or discard it")
			}
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "policy.draft_created",
			TargetType: "policy_version", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"basedOnVersionId": base.ID}}); err != nil {
			return err
		}
		out, err = m.reload(ctx, tx, prop, id, now)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusCreated, out)
	return nil
}

func (m *Module) reload(ctx context.Context, tx pgx.Tx, prop *auth.Property, id uuid.UUID, now time.Time) (VersionView, error) {
	v, err := LoadVersion(ctx, tx, prop, id)
	if err != nil {
		return VersionView{}, err
	}
	current, err := Latest(ctx, tx, prop, now)
	if err != nil {
		return VersionView{}, err
	}
	return m.view(ctx, tx, prop, v, current.ID, now)
}

// lockDraft locks a draft and checks the caller's revision precondition.
func lockDraft(ctx context.Context, tx pgx.Tx, prop *auth.Property, id uuid.UUID, revision int) (*Version, error) {
	v, err := scanVersion(tx.QueryRow(ctx, `SELECT `+versionCols+` FROM policy_versions WHERE id = $1 AND property_id = $2 FOR UPDATE`, id, prop.ID), prop)
	if db.IsNoRows(err) {
		return nil, httpx.NotFound("policy version")
	}
	if err != nil {
		return nil, err
	}
	if v.Status != StatusDraft {
		return nil, httpx.Conflict(CodeNotDraft, "only drafts can be changed; published versions are immutable").With("status", v.Status)
	}
	if v.Revision != revision {
		return nil, httpx.Conflict(CodeStaleRevision, "the draft was changed by someone else; reload it and reapply your edits").
			With("currentRevision", v.Revision)
	}
	return v, nil
}

type updateDraftInput struct {
	Revision *int   `json:"revision" binding:"required,min=1"`
	Rules    *Rules `json:"rules" binding:"required"`
}

func (m *Module) updateDraft(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "versionId", "policy version")
	if err != nil {
		return err
	}
	var in updateDraftInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	if err := in.Rules.Validate(); err != nil {
		return err
	}
	p, prop, now := auth.FromContext(c), auth.PropertyFrom(c), m.Clock.Now()
	var out VersionView
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := lockDraft(ctx, tx, prop, id, *in.Revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE policy_versions SET rules = $2, revision = revision + 1, updated_at = $3 WHERE id = $1`,
			id, *in.Rules, now); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "policy.draft_updated",
			TargetType: "policy_version", TargetID: id.String(), RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"revision": *in.Revision + 1}}); err != nil {
			return err
		}
		out, err = m.reload(ctx, tx, prop, id, now)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

func (m *Module) discardDraft(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "versionId", "policy version")
	if err != nil {
		return err
	}
	revision, err := strconv.Atoi(c.Query("revision"))
	if err != nil || revision < 1 {
		return httpx.Invalid(httpx.Field("revision", "required", "the draft revision is required as a query parameter"))
	}
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := lockDraft(ctx, tx, prop, id, revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM policy_versions WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "policy.draft_discarded",
			TargetType: "policy_version", TargetID: id.String(), RequestID: httpx.RequestID(c)})
	})
	if err != nil {
		return err
	}
	c.Status(http.StatusNoContent)
	return nil
}

// ---- Publication ----

type publishInput struct {
	Revision         *int       `json:"revision" binding:"required,min=1"`
	EffectiveFrom    *time.Time `json:"effectiveFrom"`
	EffectiveDate    *string    `json:"effectiveDate" binding:"omitempty,date"`
	Reason           string     `json:"reason" binding:"required,min=1,max=500"`
	SignOffReference *string    `json:"signOffReference" binding:"omitempty,min=1,max=200"`
}

// EffectiveInstant resolves the publication instant: an explicit UTC timestamp, the start (local
// midnight) of a property-local date, or now. It must not be in the past.
func EffectiveInstant(effectiveFrom *time.Time, effectiveDate *string, loc *time.Location, now time.Time) (time.Time, error) {
	if effectiveFrom != nil && effectiveDate != nil {
		return time.Time{}, httpx.Invalid(httpx.Field("effectiveDate", "exclusive", "use either effectiveFrom or effectiveDate"))
	}
	at := now
	field := "effectiveFrom"
	switch {
	case effectiveFrom != nil:
		at = effectiveFrom.UTC().Truncate(time.Second)
	case effectiveDate != nil:
		d, _ := dates.Parse(*effectiveDate)
		at, field = dates.LocalInstant(d, 0, loc), "effectiveDate"
	}
	if at.Before(now.Truncate(time.Second)) {
		return time.Time{}, httpx.Invalid(httpx.Field(field, "past", "a policy cannot take effect in the past"))
	}
	if at.After(now.AddDate(3, 0, 0)) {
		return time.Time{}, httpx.Invalid(httpx.Field(field, "range", "a policy can be scheduled at most 3 years ahead"))
	}
	return at, nil
}

func (m *Module) publish(c *gin.Context) error {
	id, err := httpx.PathUUID(c, "versionId", "policy version")
	if err != nil {
		return err
	}
	var in publishInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, now := auth.FromContext(c), auth.PropertyFrom(c), m.Clock.Now()
	at, err := EffectiveInstant(in.EffectiveFrom, in.EffectiveDate, prop.Location, now)
	if err != nil {
		return err
	}
	var out VersionView
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		// Serialise publication within the property, then check the draft's revision.
		if _, err := lockSettings(ctx, tx, prop.ID); err != nil {
			return err
		}
		v, err := lockDraft(ctx, tx, prop, id, *in.Revision)
		if err != nil {
			return err
		}
		if err := v.Rules.Validate(); err != nil {
			return err
		}
		var latest time.Time
		var latestID uuid.UUID
		var maxNo int
		if err := tx.QueryRow(ctx, `SELECT id, effective_from, (SELECT max(version_no) FROM policy_versions WHERE property_id = $1)
			FROM policy_versions WHERE property_id = $1 AND status = 'published' ORDER BY effective_from DESC LIMIT 1`, prop.ID).
			Scan(&latestID, &latest, &maxNo); err != nil {
			return err
		}
		if !at.After(latest) {
			return httpx.Conflict(CodeEffectiveConflict, "the policy must take effect after the latest published version").
				With("latestEffectiveFrom", latest).With("latestVersionId", latestID)
		}
		if _, err := tx.Exec(ctx, `UPDATE policy_versions SET status = 'published', version_no = $2, effective_from = $3, published_at = $4,
			published_by = $5, publish_reason = $6, sign_off_reference = $7, updated_at = $4 WHERE id = $1`,
			id, maxNo+1, at, now, p.IdentityID, in.Reason, in.SignOffReference); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO policy_publications (tenant_id, property_id, id, action, version_id, previous_version_id,
			effective_from, reason, sign_off_reference, actor_id, occurred_at) VALUES ($1, $2, $3, 'published', $4, $5, $6, $7, $8, $9, $10)`,
			p.TenantID, prop.ID, ids.New(), id, latestID, at, in.Reason, in.SignOffReference, p.IdentityID, now); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID, Action: "policy.published",
			TargetType: "policy_version", TargetID: id.String(), Reason: in.Reason, RequestID: httpx.RequestID(c),
			Metadata: map[string]any{"versionNo": maxNo + 1, "previousVersionId": latestID, "effectiveFrom": at,
				"signOffReference": in.SignOffReference}}); err != nil {
			return err
		}
		out, err = m.reload(ctx, tx, prop, id, now)
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

type activationInput struct {
	Enabled *bool  `json:"enabled" binding:"required"`
	Reason  string `json:"reason" binding:"required,min=1,max=500"`
}

// setActivation switches whether published non-legacy versions apply to new quotes, bookings, and
// documents. Existing holds and reservations keep their pinned version either way.
func (m *Module) setActivation(c *gin.Context) error {
	var in activationInput
	if err := httpx.BindJSON(c, &in); err != nil {
		return err
	}
	p, prop, now := auth.FromContext(c), auth.PropertyFrom(c), m.Clock.Now()
	var out Overview
	err := m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		was, err := lockSettings(ctx, tx, prop.ID)
		if err != nil {
			return err
		}
		if was != *in.Enabled {
			if _, err := tx.Exec(ctx, `UPDATE property_policy_settings SET enabled = $2, updated_by = $3, updated_at = $4 WHERE property_id = $1`,
				prop.ID, *in.Enabled, p.IdentityID, now); err != nil {
				return err
			}
			action := "activation_disabled"
			if *in.Enabled {
				action = "activation_enabled"
			}
			if _, err := tx.Exec(ctx, `INSERT INTO policy_publications (tenant_id, property_id, id, action, reason, actor_id, occurred_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`, p.TenantID, prop.ID, ids.New(), action, in.Reason, p.IdentityID, now); err != nil {
				return err
			}
			if err := audit.Record(ctx, tx, audit.Event{TenantID: &p.TenantID, PropertyID: &prop.ID, ActorID: &p.IdentityID,
				Action: "policy." + action, TargetType: "property", TargetID: prop.ID.String(), Reason: in.Reason,
				RequestID: httpx.RequestID(c)}); err != nil {
				return err
			}
		}
		o, err := m.loadOverview(ctx, tx, prop, now)
		if err == nil {
			out = *o
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// ---- History ----

// HistoryItem is one publication or activation event.
type HistoryItem struct {
	EventID           uuid.UUID  `json:"eventId"`
	Action            string     `json:"action"`
	PolicyVersionID   *uuid.UUID `json:"policyVersionId"`
	VersionNo         *int       `json:"versionNo"`
	PreviousVersionID *uuid.UUID `json:"previousVersionId"`
	PreviousVersionNo *int       `json:"previousVersionNo"`
	EffectiveFrom     *time.Time `json:"effectiveFrom"`
	Reason            string     `json:"reason"`
	SignOffReference  *string    `json:"signOffReference"`
	ActorEmail        *string    `json:"actorEmail"`
	OccurredAt        time.Time  `json:"occurredAt"`
}

type historyCursor struct {
	At time.Time `json:"t"`
	ID uuid.UUID `json:"i"`
}

func (m *Module) history(c *gin.Context) error {
	page, err := httpx.ParsePage(c)
	if err != nil {
		return err
	}
	var cur historyCursor
	has, err := page.Decode(&cur)
	if err != nil {
		return err
	}
	prop := auth.PropertyFrom(c)
	var items []HistoryItem
	err = m.inTx(c, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT h.id, h.action, h.version_id, v.version_no, h.previous_version_id, pv.version_no, h.effective_from, h.reason,
			       h.sign_off_reference, i.email, h.occurred_at
			FROM policy_publications h
			LEFT JOIN policy_versions v ON v.id = h.version_id
			LEFT JOIN policy_versions pv ON pv.id = h.previous_version_id
			LEFT JOIN identities i ON i.id = h.actor_id
			WHERE h.property_id = $1 AND (NOT $2 OR (h.occurred_at, h.id) < ($3, $4))
			ORDER BY h.occurred_at DESC, h.id DESC LIMIT $5`, prop.ID, has, cur.At, cur.ID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[HistoryItem])
		for i := range items {
			items[i].OccurredAt, items[i].EffectiveFrom = items[i].OccurredAt.UTC(), utcPtr(items[i].EffectiveFrom)
		}
		return err
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, httpx.Paginate(items, page.Limit, func(h HistoryItem) any { return historyCursor{At: h.OccurredAt, ID: h.EventID} }))
	return nil
}

// utcPtr renders timestamps in UTC, as the contract requires (the session zone may differ).
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
