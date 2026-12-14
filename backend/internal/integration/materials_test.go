package integration_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/rontech/booking-platform-poc/backend/internal/platform/ids"
	"github.com/rontech/booking-platform-poc/backend/internal/testutil"
)

// invTenant is a tenant seeded directly in the database (as the schema owner) with one published
// property, one room, and a bearer session for a staff member holding the given permissions.
type invTenant struct {
	Client   *testutil.Client
	TenantID string
	PropID   string
	RoomID   string
}

func (it invTenant) base() string { return "/properties/" + it.PropID }

func seedInventoryTenant(t *testing.T, e *testutil.Env, slug string, perms ...string) invTenant {
	t.Helper()
	tenant, ident, role, member, prop, rt, room := ids.New(), ids.New(), ids.New(), ids.New(), ids.New(), ids.New(), ids.New()
	e.Exec(`INSERT INTO tenants (id, name, slug) VALUES ($1, $2, $3)`, tenant, slug+" Hotels", slug)
	e.Exec(`INSERT INTO identities (id, email, email_normalized, password_hash, full_name) VALUES ($1, $2, $2, 'x', 'Staff')`, ident, slug+"@inv.test")
	e.Exec(`INSERT INTO roles (tenant_id, id, name) VALUES ($1, $2, 'Inventory')`, tenant, role)
	if len(perms) == 0 {
		e.Exec(`INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, code FROM permissions`, tenant, role)
	} else {
		e.Exec(`INSERT INTO role_permissions (tenant_id, role_id, permission_code) SELECT $1, $2, unnest($3::text[])`, tenant, role, perms)
	}
	e.Exec(`INSERT INTO memberships (tenant_id, id, identity_id) VALUES ($1, $2, $3)`, tenant, member, ident)
	e.Exec(`INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ($1, $2, $3)`, tenant, member, role)
	e.Exec(`INSERT INTO properties (tenant_id, id, name, slug, timezone, currency, status) VALUES ($1, $2, 'Main', $3, 'UTC', 'USD', 'published')`,
		tenant, prop, slug+"-main")
	e.Exec(`INSERT INTO property_assignments (tenant_id, membership_id, property_id) VALUES ($1, $2, $3)`, tenant, member, prop)
	e.Exec(`INSERT INTO room_types (tenant_id, property_id, id, code, name, max_adults, max_occupancy, base_rate_minor)
		VALUES ($1, $2, $3, 'STD', 'Standard', 2, 2, 10000)`, tenant, prop, rt)
	e.Exec(`INSERT INTO rooms (tenant_id, property_id, id, room_type_id, number) VALUES ($1, $2, $3, $4, '101')`, tenant, prop, room, rt)
	token, hash := ids.Token()
	e.Exec(`INSERT INTO sessions (id, token_hash, identity_id, tenant_id, kind, csrf_token, expires_at)
		VALUES ($1, $2, $3, $4, 'staff', 'csrf', '2100-01-01')`, ids.New(), hash, ident, tenant)
	return invTenant{Client: &testutil.Client{Env: e, Token: token}, TenantID: tenant.String(), PropID: prop.String(), RoomID: room.String()}
}

type catalog struct {
	Main, Floor, Dept, Supplier, Material string
}

func seedCatalog(t *testing.T, it invTenant, threshold any) catalog {
	t.Helper()
	c := it.Client
	var cat catalog
	cat.Main = c.Do("POST", it.base()+"/storage-locations", map[string]any{"name": "Main store", "code": "main"}).Must(t, 201).Str("locationId")
	cat.Floor = c.Do("POST", it.base()+"/storage-locations", map[string]any{"name": "Floor 1 closet", "code": "F1"}).Must(t, 201).Str("locationId")
	cat.Dept = c.Do("POST", it.base()+"/departments", map[string]any{"name": "Housekeeping", "code": "HK"}).Must(t, 201).Str("departmentId")
	cat.Supplier = c.Do("POST", it.base()+"/suppliers", map[string]any{"name": "Paper Co", "leadTimeDays": 3}).Must(t, 201).Str("supplierId")
	m := c.Do("POST", it.base()+"/materials", map[string]any{"sku": "tp-01", "name": "Toilet paper", "categoryName": "Amenities",
		"baseUnit": "Roll", "reorderThreshold": threshold, "supplierId": cat.Supplier}).Must(t, 201)
	if m.Str("sku") != "TP-01" || m.Str("baseUnit") != "roll" || m.Str("supplierName") != "Paper Co" || m.Str("propertyId") != it.PropID {
		t.Fatalf("unexpected material: %s", m.Raw)
	}
	cat.Material = m.Str("materialId")
	return cat
}

func move(c *testutil.Client, it invTenant, body map[string]any) testutil.Resp {
	return c.Do("POST", it.base()+"/stock-movements", body)
}

func balanceAt(t *testing.T, it invTenant, location string) string {
	t.Helper()
	r := it.Client.Do("GET", it.base()+"/stock-balances?locationId="+location, nil).Must(t, 200)
	items, _ := testutil.Get(r.Body, "items").([]any)
	if len(items) != 1 {
		t.Fatalf("expected one balance at %s: %s", location, r.Raw)
	}
	return fmt.Sprint(testutil.Get(items[0], "quantity"))
}

func TestMaterialStockLifecycle(t *testing.T) {
	e := testutil.NewEnv(t)
	it := seedInventoryTenant(t, e, "inva")
	cat := seedCatalog(t, it, 5)
	c := it.Client

	r := move(c, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 20, "toLocationId": cat.Main,
		"supplierId": cat.Supplier, "lotCode": "L-1", "expiresOn": "2027-01-01", "reason": "delivery"}).Must(t, 201)
	if len(testutil.Get(r.Body, "movementIds").([]any)) != 1 || fmt.Sprint(testutil.Get(r.Body, "updatedBalances.0.quantity")) != "20" {
		t.Fatalf("unexpected receipt response: %s", r.Raw)
	}
	if r.Str("updatedBalances.0.lotCode") != "L-1" || r.Str("updatedBalances.0.expiresOn") != "2027-01-01" {
		t.Fatalf("lot not recorded: %s", r.Raw)
	}
	// Un-lotted receipt and lot-specific transfer.
	move(c, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 4, "toLocationId": cat.Main, "reason": "top up"}).Must(t, 201)
	tr := move(c, it, map[string]any{"movementType": "transfer", "materialId": cat.Material, "quantity": 8, "fromLocationId": cat.Main,
		"toLocationId": cat.Floor, "lotCode": "L-1", "reason": "restock floor"}).Must(t, 201)
	if len(testutil.Get(tr.Body, "movementIds").([]any)) != 2 || len(testutil.Get(tr.Body, "updatedBalances").([]any)) != 2 {
		t.Fatalf("transfer should produce paired rows: %s", tr.Raw)
	}
	move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 3, "fromLocationId": cat.Floor,
		"lotCode": "L-1", "departmentId": cat.Dept, "roomId": it.RoomID, "reason": "room 101 turn-down"}).Must(t, 201)
	move(c, it, map[string]any{"movementType": "adjustment", "materialId": cat.Material, "quantity": -1, "fromLocationId": cat.Main,
		"reason": "cycle count"}).Must(t, 201)

	// Overdraw is rejected and leaves balances untouched.
	over := move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 10, "fromLocationId": cat.Floor,
		"lotCode": "L-1", "reason": "too much"}).Must(t, 409)
	if over.Str("code") != "INSUFFICIENT_STOCK" || fmt.Sprint(testutil.Get(over.Body, "availableQuantity")) != "5" {
		t.Fatalf("unexpected overdraw problem: %s", over.Raw)
	}
	// Scale and reference validation.
	move(c, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 1.5, "toLocationId": cat.Main, "reason": "x"}).Must(t, 422)
	move(c, it, map[string]any{"movementType": "transfer", "materialId": cat.Material, "quantity": 1, "fromLocationId": cat.Main, "reason": "x"}).Must(t, 422)
	move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 1, "fromLocationId": cat.Main,
		"lotCode": "NOPE", "reason": "x"}).Must(t, 422)

	if got := e.QueryInt(`SELECT sum(quantity)::bigint FROM stock_balances`); got != 20 {
		t.Fatalf("expected property total 20, got %d", got)
	}
	if got := e.QueryInt(`SELECT sum(direction * quantity)::bigint FROM stock_movements`); got != 20 {
		t.Fatalf("ledger does not reconcile with balances: %d", got)
	}
	if got := e.QueryInt(`SELECT count(*) FROM stock_movements WHERE department_id IS NOT NULL AND room_id IS NOT NULL`); got != 1 {
		t.Fatalf("expected attributed consumption, got %d", got)
	}

	mv := c.Do("GET", it.base()+"/stock-movements", nil).Must(t, 200)
	items := testutil.Get(mv.Body, "items").([]any)
	if len(items) != 5 { // two receipts, one collapsed transfer, consumption, adjustment
		t.Fatalf("expected 5 movement rows, got %d: %s", len(items), mv.Raw)
	}
	byType := map[string]any{}
	for _, it := range items {
		byType[fmt.Sprint(testutil.Get(it, "movementType"))] = it
	}
	if fmt.Sprint(testutil.Get(byType["transfer"], "quantityDelta")) != "8" || testutil.Get(byType["transfer"], "toLocationName") != "Floor 1 closet" ||
		testutil.Get(byType["transfer"], "fromLocationName") != "Main store" {
		t.Fatalf("transfer row: %v", byType["transfer"])
	}
	if fmt.Sprint(testutil.Get(byType["consumption"], "quantityDelta")) != "-3" || testutil.Get(byType["consumption"], "roomNumber") != "101" ||
		testutil.Get(byType["consumption"], "departmentName") != "Housekeeping" {
		t.Fatalf("consumption row: %v", byType["consumption"])
	}
	if fmt.Sprint(testutil.Get(byType["adjustment"], "quantityDelta")) != "-1" {
		t.Fatalf("adjustment row: %v", byType["adjustment"])
	}
	adj := c.Do("GET", it.base()+"/stock-movements?movementType=adjustment&limit=1", nil).Must(t, 200)
	if len(testutil.Get(adj.Body, "items").([]any)) != 1 || testutil.Get(adj.Body, "nextCursor") != nil {
		t.Fatalf("filtered movements: %s", adj.Raw)
	}
	page1 := c.Do("GET", it.base()+"/stock-movements?limit=2", nil).Must(t, 200)
	page2 := c.Do("GET", it.base()+"/stock-movements?limit=2&cursor="+page1.Str("nextCursor"), nil).Must(t, 200)
	if testutil.Get(page2.Body, "items.0.movementId") == testutil.Get(page1.Body, "items.0.movementId") {
		t.Fatal("cursor pagination did not advance")
	}

	// Low stock: total 20 vs threshold 5. Crossing below emits exactly one outbox event.
	if n := len(testutil.Get(c.Do("GET", it.base()+"/low-stock-alerts", nil).Must(t, 200).Body, "items").([]any)); n != 0 {
		t.Fatalf("no alert expected yet, got %d", n)
	}
	move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 11, "fromLocationId": cat.Main,
		"lotCode": "L-1", "reason": "event"}).Must(t, 201) // total 9
	move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 5, "fromLocationId": cat.Floor,
		"lotCode": "L-1", "reason": "event"}).Must(t, 201) // total 4: crosses below 5
	move(c, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 1, "fromLocationId": cat.Main,
		"reason": "event"}).Must(t, 201) // total 3: already low
	if n := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE event_type = 'stock.low'`); n != 1 {
		t.Fatalf("expected exactly one stock.low event, got %d", n)
	}
	alerts := c.Do("GET", it.base()+"/low-stock-alerts", nil).Must(t, 200)
	if fmt.Sprint(testutil.Get(alerts.Body, "items.0.currentQuantity")) != "3" || fmt.Sprint(testutil.Get(alerts.Body, "items.0.reorderThreshold")) != "5" {
		t.Fatalf("unexpected alert: %s", alerts.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE id = $1::uuid`, alerts.Str("items.0.alertId")); n != 1 {
		t.Fatalf("alertId should reference the stock.low event: %s", alerts.Raw)
	}
	low := c.Do("GET", it.base()+"/stock-balances?lowStockOnly=true", nil).Must(t, 200)
	if testutil.Get(low.Body, "items.0.isLowStock") != true {
		t.Fatalf("lowStockOnly: %s", low.Raw)
	}
	// Replenishment and re-crossing emits a second event.
	move(c, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 10, "toLocationId": cat.Main, "reason": "po"}).Must(t, 201)
	move(c, it, map[string]any{"movementType": "waste", "materialId": cat.Material, "quantity": 9, "fromLocationId": cat.Main, "reason": "water damage"}).Must(t, 201)
	if n := e.QueryInt(`SELECT count(*) FROM outbox_events WHERE event_type = 'stock.low'`); n != 2 {
		t.Fatalf("expected a second stock.low event after re-crossing, got %d", n)
	}

	// Catalogue edits and listings.
	p := c.Do("PATCH", it.base()+"/materials/"+cat.Material, map[string]any{"reorderThreshold": 2, "categoryName": "Paper"}).Must(t, 200)
	if fmt.Sprint(testutil.Get(p.Body, "reorderThreshold")) != "2" || p.Str("categoryName") != "Paper" {
		t.Fatalf("patch material: %s", p.Raw)
	}
	dup := c.Do("POST", it.base()+"/materials", map[string]any{"sku": "TP-01", "name": "Dup", "categoryName": "", "baseUnit": "roll", "reorderThreshold": 0}).Must(t, 409)
	if dup.Str("materialId") != cat.Material {
		t.Fatalf("duplicate SKU should point at the existing material: %s", dup.Raw)
	}
	for _, path := range []string{"/materials?q=toilet", "/suppliers", "/storage-locations", "/departments"} {
		if n := len(testutil.Get(c.Do("GET", it.base()+path, nil).Must(t, 200).Body, "items").([]any)); n == 0 {
			t.Fatalf("%s returned no items", path)
		}
	}
	if n := e.QueryInt(`SELECT count(*) FROM audit_events WHERE action = 'stock.movement_recorded'`); n < 10 {
		t.Fatalf("movements should be audited, got %d", n)
	}
}

func TestMaterialConcurrentDeductions(t *testing.T) {
	e := testutil.NewEnv(t)
	it := seedInventoryTenant(t, e, "invc")
	cat := seedCatalog(t, it, 0)
	move(it.Client, it, map[string]any{"movementType": "receipt", "materialId": cat.Material, "quantity": 20, "toLocationId": cat.Main, "reason": "x"}).Must(t, 201)

	var wg sync.WaitGroup
	statuses := make(chan int, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- move(it.Client, it, map[string]any{"movementType": "consumption", "materialId": cat.Material, "quantity": 3,
				"fromLocationId": cat.Main, "departmentId": cat.Dept, "reason": "rush"}).Status
		}()
	}
	wg.Wait()
	close(statuses)
	ok, conflict := 0, 0
	for s := range statuses {
		switch s {
		case 201:
			ok++
		case 409:
			conflict++
		default:
			t.Fatalf("unexpected status %d", s)
		}
	}
	if ok != 6 || conflict != 4 {
		t.Fatalf("expected 6 successes and 4 conflicts, got %d/%d", ok, conflict)
	}
	if q := balanceAt(t, it, cat.Main); q != "2" {
		t.Fatalf("expected final balance 2, got %s", q)
	}
	if n := e.QueryInt(`SELECT count(*) FROM stock_movements WHERE movement_type = 'consumption'`); n != 6 {
		t.Fatalf("expected 6 consumption rows, got %d", n)
	}
	if n := e.QueryInt(`SELECT sum(direction * quantity)::bigint FROM stock_movements`); n != 2 {
		t.Fatalf("ledger sum %d does not match balance", n)
	}
}

func TestMaterialCrossTenantIsolation(t *testing.T) {
	e := testutil.NewEnv(t)
	a := seedInventoryTenant(t, e, "inv-a")
	b := seedInventoryTenant(t, e, "inv-b")
	catA := seedCatalog(t, a, 1)
	catB := seedCatalog(t, b, 1)

	// Tenant A cannot reach tenant B's property at all.
	a.Client.Do("GET", b.base()+"/materials", nil).Must(t, 404)
	a.Client.Do("POST", b.base()+"/stock-movements", map[string]any{"movementType": "receipt", "materialId": catB.Material,
		"quantity": 1, "toLocationId": catB.Main, "reason": "x"}).Must(t, 404)
	// Foreign IDs inside A's own property are not usable.
	move(a.Client, a, map[string]any{"movementType": "receipt", "materialId": catB.Material, "quantity": 1, "toLocationId": catA.Main, "reason": "x"}).Must(t, 422)
	move(a.Client, a, map[string]any{"movementType": "receipt", "materialId": catA.Material, "quantity": 1, "toLocationId": catB.Main, "reason": "x"}).Must(t, 422)
	move(a.Client, a, map[string]any{"movementType": "receipt", "materialId": catA.Material, "quantity": 1, "toLocationId": catA.Main,
		"supplierId": catB.Supplier, "reason": "x"}).Must(t, 422)
	move(a.Client, a, map[string]any{"movementType": "consumption", "materialId": catA.Material, "quantity": 1, "fromLocationId": catA.Main,
		"roomId": b.RoomID, "reason": "x"}).Must(t, 422)
	a.Client.Do("PATCH", a.base()+"/materials/"+catB.Material, map[string]any{"name": "hijack"}).Must(t, 404)
	// Catalogues are isolated even with identical SKUs.
	list := a.Client.Do("GET", a.base()+"/materials", nil).Must(t, 200)
	if n := len(testutil.Get(list.Body, "items").([]any)); n != 1 || list.Str("items.0.materialId") != catA.Material {
		t.Fatalf("tenant A sees foreign materials: %s", list.Raw)
	}
	if n := e.QueryInt(`SELECT count(*) FROM stock_movements`); n != 0 {
		t.Fatalf("no movement should have been written, got %d", n)
	}
}

func TestMaterialPermissions(t *testing.T) {
	e := testutil.NewEnv(t)
	owner := seedInventoryTenant(t, e, "inv-p")
	cat := seedCatalog(t, owner, 0)
	reader := seedInventoryTenant(t, e, "inv-r", "inventory.read", "properties.all")
	// A separate tenant's read-only user; reuse its own property for the permission checks.
	reader.Client.Do("GET", reader.base()+"/stock-balances", nil).Must(t, 200)
	reader.Client.Do("POST", reader.base()+"/storage-locations", map[string]any{"name": "X", "code": "X"}).Must(t, 403)
	reader.Client.Do("POST", reader.base()+"/stock-movements", map[string]any{"movementType": "receipt", "materialId": cat.Material,
		"quantity": 1, "toLocationId": cat.Main, "reason": "x"}).Must(t, 403)
	noInv := seedInventoryTenant(t, e, "inv-n", "reservations.read", "properties.all")
	noInv.Client.Do("GET", noInv.base()+"/materials", nil).Must(t, 403)
}
