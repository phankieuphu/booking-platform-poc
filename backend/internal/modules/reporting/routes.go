// Package reporting derives dashboards and reports from committed allocations, room blocks, and
// posted financial entries. Nothing here is stored; every figure is recomputed from source rows.
package reporting

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/dates"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/httpx"
	"github.com/rontech/booking-platform-poc/backend/internal/platform/money"
)

// Module wires reporting endpoints.
type Module struct{ app.Deps }

// MaxReportDays bounds the inclusive report range.
const MaxReportDays = 366

// Routes registers reporting endpoints on the property-scoped group.
func (m *Module) Routes(prop *gin.RouterGroup) {
	read := auth.Require(auth.PermReportsRead)
	prop.GET("/reports/dashboard", read, httpx.Handle(m.dashboard))
	prop.GET("/reports/operations", read, httpx.Handle(m.operations))
}

// Metrics is one period (or the totals) of the dashboard report. Money fields are nil when the
// caller lacks reports.financial or, for ADR and RevPAR, when the denominator is zero.
type Metrics struct {
	OccupiedRoomNights     int64        `json:"occupiedRoomNights"`
	SellableRoomNights     int64        `json:"sellableRoomNights"`
	OutOfServiceRoomNights int64        `json:"outOfServiceRoomNights"`
	OccupancyRate          *float64     `json:"occupancyRate"`
	LodgingRevenue         *money.Money `json:"lodgingRevenue"`
	FeesTotal              *money.Money `json:"feesTotal"`
	TaxTotal               *money.Money `json:"taxTotal"`
	PaymentsCollected      *money.Money `json:"paymentsCollected"`
	CashRefunds            *money.Money `json:"cashRefunds"`
	ADR                    *money.Money `json:"adr"`
	RevPAR                 *money.Money `json:"revpar"`
}

// PeriodRow is a bucketed period.
type PeriodRow struct {
	PeriodStart string `json:"periodStart"`
	PeriodEnd   string `json:"periodEnd"`
	Metrics
}

// Report is the PropertyReportResponse.
type Report struct {
	PropertyID   uuid.UUID   `json:"propertyId"`
	PropertyName string      `json:"propertyName"`
	Currency     string      `json:"currency"`
	TimeZone     string      `json:"timeZone"`
	From         string      `json:"from"`
	To           string      `json:"to"`
	Granularity  string      `json:"granularity"`
	Totals       Metrics     `json:"totals"`
	Periods      []PeriodRow `json:"periods"`
	Notes        []string    `json:"notes"`
}

func metrics(t Totals, currency string, financial bool) Metrics {
	out := Metrics{OccupiedRoomNights: t.Occupied, SellableRoomNights: t.Sellable, OutOfServiceRoomNights: t.OutOfService,
		OccupancyRate: Occupancy(t)}
	if !financial {
		return out
	}
	m := func(v int64) *money.Money { x := money.New(v, currency); return &x }
	opt := func(v *int64) *money.Money {
		if v == nil {
			return nil
		}
		return m(*v)
	}
	out.LodgingRevenue, out.FeesTotal, out.TaxTotal = m(t.Lodging), m(t.Fees), m(t.Tax)
	out.PaymentsCollected, out.CashRefunds = m(t.Payments), m(t.Refunds)
	out.ADR, out.RevPAR = opt(ADR(t)), opt(RevPAR(t))
	return out
}

func (m *Module) dashboard(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	from, _, err := httpx.QueryDate(c, "from", true)
	if err != nil {
		return err
	}
	to, _, err := httpx.QueryDate(c, "to", true)
	if err != nil {
		return err
	}
	if to.Before(from) {
		return httpx.Invalid(httpx.Field("to", "range", "must be on or after from"))
	}
	if dates.NightCount(from, to)+1 > MaxReportDays {
		return httpx.Invalid(httpx.Field("to", "range", "reports are limited to 366 days"))
	}
	granularity, err := httpx.QueryEnum(c, "granularity", Daily, Weekly, Monthly)
	if err != nil {
		return err
	}
	if granularity == "" {
		granularity = Daily
	}
	var days []Day
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		var e error
		days, e = loadDays(ctx, tx, prop.ID, from, to)
		return e
	})
	if err != nil {
		return err
	}
	financial := p.Can(auth.PermReportsFinancial)
	buckets := Buckets(from, to, granularity)
	var total Totals
	for _, d := range days {
		total.Add(d)
	}
	rep := Report{PropertyID: prop.ID, PropertyName: prop.Name, Currency: prop.Currency, TimeZone: prop.Timezone,
		From: dates.Format(from), To: dates.Format(to), Granularity: granularity,
		Totals: metrics(total, prop.Currency, financial), Periods: []PeriodRow{},
		Notes: []string{
			"Dates are property-local business dates; the range is inclusive of both from and to.",
			"Occupied room nights count actual stay activity: in-house and completed (checked-out or transferred-from) room allocations per night. Confirmed reservations that have not checked in, holds, no-shows, and released allocations are excluded.",
			"Sellable room nights are active rooms minus rooms under a maintenance or out-of-service block that night.",
			"Lodging revenue is posted room charges net of room discounts and room-charge credits, attributed to each entry's business date. Fees, taxes, payments, and refunds are reported separately by business date.",
			"ADR = lodging revenue / occupied room nights; RevPAR = lodging revenue / sellable room nights; rounded half away from zero in minor units; null when the denominator is zero.",
			"All amounts are in the property currency (" + prop.Currency + "); a property has exactly one currency, so no currency grouping is required.",
			"Room counts use the current active room inventory; historical room activations are not tracked.",
		}}
	if !financial {
		rep.Notes = append(rep.Notes, "Financial metrics are null because the caller lacks the reports.financial permission.")
	}
	for i, t := range Aggregate(days, buckets) {
		rep.Periods = append(rep.Periods, PeriodRow{PeriodStart: dates.Format(buckets[i].Start), PeriodEnd: dates.Format(buckets[i].End),
			Metrics: metrics(t, prop.Currency, financial)})
	}
	c.JSON(http.StatusOK, rep)
	return nil
}

// loadDays gathers per-night inputs for [from, to] from committed rows.
func loadDays(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, from, to time.Time) ([]Day, error) {
	rows, err := tx.Query(ctx, `
		WITH days AS (SELECT g::date AS d FROM generate_series($2::date, $3::date, interval '1 day') g),
		active AS (SELECT count(*) AS n FROM rooms WHERE property_id = $1 AND is_active),
		fin AS (
		  SELECT business_date AS d,
		    coalesce(sum(CASE WHEN category = 'room' AND entry_type = 'charge' THEN amount_minor
		                      WHEN category = 'room' AND entry_type = 'credit' THEN -amount_minor END), 0) AS lodging,
		    coalesce(sum(CASE WHEN category IN ('fee', 'other') AND entry_type = 'charge' THEN amount_minor
		                      WHEN category IN ('fee', 'other') AND entry_type = 'credit' THEN -amount_minor END), 0) AS fees,
		    coalesce(sum(CASE WHEN category = 'tax' AND entry_type = 'charge' THEN amount_minor
		                      WHEN category = 'tax' AND entry_type = 'credit' THEN -amount_minor END), 0) AS tax,
		    coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'payment'), 0) AS payments,
		    coalesce(sum(amount_minor) FILTER (WHERE entry_type = 'refund'), 0) AS refunds
		  FROM folio_entries WHERE property_id = $1 AND business_date BETWEEN $2 AND $3
		  GROUP BY business_date)
		SELECT days.d,
		  (SELECT count(*) FROM room_allocations a WHERE a.property_id = $1
		     AND a.status IN ('in_house', 'completed') AND a.stay @> days.d),
		  (SELECT count(DISTINCT b.room_id) FROM room_blocks b JOIN rooms r ON r.id = b.room_id AND r.is_active
		     WHERE b.property_id = $1 AND b.status = 'active' AND b.during @> days.d),
		  active.n,
		  coalesce(fin.lodging, 0), coalesce(fin.fees, 0), coalesce(fin.tax, 0), coalesce(fin.payments, 0), coalesce(fin.refunds, 0)
		FROM days CROSS JOIN active LEFT JOIN fin ON fin.d = days.d
		ORDER BY days.d`, propertyID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Day
	for rows.Next() {
		var d Day
		var active int64
		if err := rows.Scan(&d.Date, &d.Occupied, &d.OutOfService, &active, &d.Lodging, &d.Fees, &d.Tax, &d.Payments, &d.Refunds); err != nil {
			return nil, err
		}
		d.Sellable = active - d.OutOfService
		out = append(out, d)
	}
	return out, rows.Err()
}

// Operations is the front-desk snapshot for one business date.
type Operations struct {
	BusinessDate      string `json:"businessDate"`
	Arrivals          int64  `json:"arrivals"`
	Departures        int64  `json:"departures"`
	InHouse           int64  `json:"inHouse"`
	AvailableRooms    int64  `json:"availableRooms"`
	OutOfServiceRooms int64  `json:"outOfServiceRooms"`
	RoomsCleaning     int64  `json:"roomsCleaning"`
	PendingHolds      int64  `json:"pendingHolds"`
	LowStockMaterials int64  `json:"lowStockMaterials"`
}

func (m *Module) operations(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	now := m.Clock.Now()
	day, ok, err := httpx.QueryDate(c, "date", false)
	if err != nil {
		return err
	}
	if !ok {
		day = prop.BusinessDate(now)
	}
	out := Operations{BusinessDate: dates.Format(day)}
	err = m.DB.InTenant(c.Request.Context(), p.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT
			  (SELECT count(*) FROM reservations WHERE property_id = $1 AND arrival = $2 AND status IN ('confirmed', 'checked_in')),
			  (SELECT count(*) FROM reservations WHERE property_id = $1 AND departure = $2 AND status IN ('checked_in', 'checked_out')),
			  (SELECT count(*) FROM reservations WHERE property_id = $1 AND status = 'checked_in' AND arrival <= $2 AND departure > $2),
			  (SELECT count(*) FROM rooms r WHERE r.property_id = $1 AND r.is_active
			     AND NOT EXISTS (SELECT 1 FROM room_blocks b WHERE b.room_id = r.id AND b.status = 'active' AND b.during @> $2::date)
			     AND NOT EXISTS (SELECT 1 FROM room_allocations a LEFT JOIN holds h ON h.id = a.hold_id
			                     WHERE a.room_id = r.id AND a.status IN ('held', 'confirmed', 'in_house') AND a.stay @> $2::date
			                       AND (a.status <> 'held' OR h.expires_at > $3))),
			  (SELECT count(DISTINCT b.room_id) FROM room_blocks b JOIN rooms r ON r.id = b.room_id AND r.is_active
			     WHERE b.property_id = $1 AND b.status = 'active' AND b.during @> $2::date),
			  (SELECT count(*) FROM rooms WHERE property_id = $1 AND is_active AND housekeeping_status IN ('dirty', 'cleaning')),
			  (SELECT count(*) FROM holds WHERE property_id = $1 AND status = 'active' AND expires_at > $3),
			  (SELECT count(*) FROM stock_thresholds t WHERE t.property_id = $1 AND t.min_quantity >
			     coalesce((SELECT sum(b.quantity) FROM stock_balances b WHERE b.property_id = $1 AND b.material_id = t.material_id), 0))`,
			prop.ID, day, now).Scan(&out.Arrivals, &out.Departures, &out.InHouse, &out.AvailableRooms, &out.OutOfServiceRooms,
			&out.RoomsCleaning, &out.PendingHolds, &out.LowStockMaterials)
	})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}
