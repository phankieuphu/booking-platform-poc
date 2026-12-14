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
	// OccupiedRoomRevenue and UnoccupiedRoomRevenue split lodging revenue on the stay_night basis;
	// they are null on the legacy basis and without reports.financial.
	OccupiedRoomRevenue   *money.Money `json:"occupiedRoomRevenue"`
	UnoccupiedRoomRevenue *money.Money `json:"unoccupiedRoomRevenue"`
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
	End          string      `json:"end"`
	Granularity  string      `json:"granularity"`
	Calculation  Calculation `json:"calculation"`
	Totals       Metrics     `json:"totals"`
	Periods      []PeriodRow `json:"periods"`
	Notes        []string    `json:"notes"`
}

func metrics(t Totals, currency string, financial bool, basis string) Metrics {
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
	out.ADR, out.RevPAR = opt(ADRFor(t, basis)), opt(RevPAR(t))
	if basis == CalcStayNight {
		out.OccupiedRoomRevenue, out.UnoccupiedRoomRevenue = m(t.OccupiedRevenue), m(t.UnoccupiedRevenue)
	}
	return out
}

func (m *Module) dashboard(c *gin.Context) error {
	p, prop := auth.FromContext(c), auth.PropertyFrom(c)
	from, _, err := httpx.QueryDate(c, "from", true)
	if err != nil {
		return err
	}
	var toP, endP *time.Time
	if v, ok, err := httpx.QueryDate(c, "to", false); err != nil {
		return err
	} else if ok {
		toP = &v
	}
	if v, ok, err := httpx.QueryDate(c, "end", false); err != nil {
		return err
	} else if ok {
		endP = &v
	}
	to, requestedWith, err := ParseRange(from, toP, endP)
	if err != nil {
		return err
	}
	basis, err := httpx.QueryEnum(c, "calculation", CalcLegacy, CalcStayNight)
	if err != nil {
		return err
	}
	if basis == "" {
		basis = CalcLegacy
	}
	today := prop.BusinessDate(m.Clock.Now())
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
		if e == nil && basis == CalcStayNight {
			e = applyStayNightBasis(ctx, tx, prop.ID, from, to, today, days)
		}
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
		From: dates.Format(from), To: dates.Format(to), End: dates.Format(to.AddDate(0, 0, 1)), Granularity: granularity,
		Calculation: Describe(basis, from, to, requestedWith, dates.Format(today)),
		Totals:      metrics(total, prop.Currency, financial, basis), Periods: []PeriodRow{},
		Notes: []string{
			"Dates are property-local business dates. The range is [from, end): `to` is the inclusive last date (legacy parameter) and `end` the exclusive one; both are returned.",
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
	if basis == CalcStayNight {
		rep.Notes = append(rep.Notes, "PREVIEW: the stay_night basis is pending finance sign-off; lodging revenue, ADR, and RevPAR use the definitions in calculation.definitions and differ from the legacy basis.")
	}
	for i, t := range Aggregate(days, buckets) {
		rep.Periods = append(rep.Periods, PeriodRow{PeriodStart: dates.Format(buckets[i].Start), PeriodEnd: dates.Format(buckets[i].End),
			Metrics: metrics(t, prop.Currency, financial, basis)})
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

// applyStayNightBasis replaces each day's lodging revenue with revenue attributed to the stay night
// of the underlying room charge (credits follow the charge they reverse), splits it into occupied
// and unoccupied revenue, and counts only realized nights (before today) for revenue and room nights. Manual room charges without a nightly price
// keep their posting business date and count as unoccupied (no stay night to match).
func applyStayNightBasis(ctx context.Context, tx pgx.Tx, propertyID uuid.UUID, from, to, today time.Time, days []Day) error {
	rows, err := tx.Query(ctx, `
		WITH ch AS (
		  SELECT e.id, e.reservation_line_id, coalesce(np.night, e.business_date) AS night, np.id IS NOT NULL AS has_night,
		         e.amount_minor - coalesce((SELECT sum(c.amount_minor) FROM folio_entries c WHERE c.applies_to_entry_id = e.id), 0) AS net
		  FROM folio_entries e LEFT JOIN nightly_prices np ON np.id = e.nightly_price_id
		  WHERE e.property_id = $1 AND e.entry_type = 'charge' AND e.category = 'room'
		    AND coalesce(np.night, e.business_date) BETWEEN $2 AND $3 AND coalesce(np.night, e.business_date) < $4),
		occ AS (
		  SELECT ch.*, ch.has_night AND EXISTS (SELECT 1 FROM room_allocations a WHERE a.reservation_line_id = ch.reservation_line_id
		         AND a.status IN ('in_house', 'completed') AND a.stay @> ch.night) AS occupied
		  FROM ch)
		SELECT night, coalesce(sum(net) FILTER (WHERE occupied), 0), coalesce(sum(net) FILTER (WHERE NOT occupied), 0)
		FROM occ GROUP BY night`, propertyID, from, to, today)
	if err != nil {
		return err
	}
	defer rows.Close()
	idx := map[string]int{}
	for i := range days {
		days[i].Lodging, days[i].OccupiedRevenue, days[i].UnoccupiedRevenue = 0, 0, 0
		// Only realized nights (before today) count on this basis, for revenue and for room nights,
		// so numerators and denominators cover the same nights.
		if !days[i].Date.Before(today) {
			days[i].Occupied, days[i].Sellable, days[i].OutOfService = 0, 0, 0
		}
		idx[dates.Format(days[i].Date)] = i
	}
	for rows.Next() {
		var night time.Time
		var occupied, unoccupied int64
		if err := rows.Scan(&night, &occupied, &unoccupied); err != nil {
			return err
		}
		if i, ok := idx[dates.Format(night)]; ok {
			days[i].OccupiedRevenue, days[i].UnoccupiedRevenue = occupied, unoccupied
			days[i].Lodging = occupied + unoccupied
		}
	}
	return rows.Err()
}
