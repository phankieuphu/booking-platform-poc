import { expect, test, type Page } from "@playwright/test";
import { Api, localDate, propertyBySlug, signInUi, uniq } from "./helpers";

async function useProperty(page: Page, propertyId: string) {
  await page.evaluate((id) => window.localStorage.setItem("hotel_portal_active_property_id", id), propertyId);
}

async function confirmStay(page: Page, button: string, confirm: string, expected: RegExp) {
  await page.getByRole("button", { name: button, exact: true }).click();
  await page.getByRole("button", { name: confirm }).click();
  await expect(page.getByText(expected).first()).toBeVisible();
}

test.describe("front desk, billing, stock and reporting", () => {
  test("walk-in, check-in, transfer, check-out, and early no-show is refused @mobile", async ({ page, context, browser }) => {
    await signInUi(page, "frontdesk@harbor.test");
    const api = new Api(page.request, context);
    const grand = await propertyBySlug(api, "harbor-grand");
    await useProperty(page, grand.propertyId);
    const today = localDate(grand.timeZone);
    const tomorrow = localDate(grand.timeZone, 1);
    const last = `Walkin${uniq()}`;

    // Walk-in through the portal.
    await page.goto("/hotel/reservations");
    await page.getByRole("button", { name: "New Walk-In / Direct Booking" }).click();
    const dlg = page.getByRole("dialog");
    await dlg.getByLabel("Arrival").fill(today);
    await dlg.getByLabel("Departure").fill(tomorrow);
    const roomType = dlg.getByLabel("Room type");
    const options = await roomType.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value).filter(Boolean));
    await roomType.selectOption(options[0]);
    await dlg.getByLabel("Guest first name").fill("Grace");
    await dlg.getByLabel("Guest last name").fill(last);
    await dlg.getByLabel("Guest email").fill(`${last.toLowerCase()}@example.com`);
    await dlg.getByRole("button", { name: "Create reservation" }).click();
    await page.waitForURL(/\/hotel\/reservations\/[0-9a-f-]{36}$/);
    const reservationId = page.url().split("/").pop()!;

    // Housekeeping readies the allocated room if a previous stay left it in cleaning.
    let res = await api.ok("GET", `/properties/${grand.propertyId}/reservations/${reservationId}`);
    const hkCtx = await browser.newContext();
    const hk = new Api(hkCtx.request, hkCtx);
    await hk.signIn("housekeeping@harbor.test");
    for (const a of res.assignments) {
      await hk.ok("POST", `/properties/${grand.propertyId}/rooms/${a.roomId}/status`, { status: "available", reason: "E2E: cleaned" });
    }
    await hkCtx.close();

    // Check in via the UI.
    await page.reload();
    await confirmStay(page, "Check In", "Confirm Check-In", /checked.in/i);
    res = await api.ok("GET", `/properties/${grand.propertyId}/reservations/${reservationId}`);
    expect(res.status).toBe("checked_in");
    const fromRoomId = res.assignments[0].roomId;

    // Transfer to a free, ready room for tonight (API; the UI dialog posts the same command).
    const cal = await api.ok("GET", `/properties/${grand.propertyId}/calendar?from=${today}&to=${tomorrow}`);
    const target = cal.rooms.find((r: any) => r.roomId !== fromRoomId && r.operationalStatus === "available" && r.allocations.length === 0 && r.operationalIntervals.length === 0);
    expect(target, "a free room to transfer into").toBeTruthy();
    res = await api.ok("POST", `/properties/${grand.propertyId}/reservations/${reservationId}/transfer`, { fromRoomId, toRoomId: target.roomId, reason: "E2E: guest request" });
    expect(res.assignments.some((a: any) => a.roomId === target.roomId)).toBe(true);
    // The old room no longer blocks tonight.
    const after = await api.ok("GET", `/properties/${grand.propertyId}/calendar?from=${today}&to=${tomorrow}`);
    const oldRow = after.rooms.find((r: any) => r.roomId === fromRoomId);
    expect(oldRow.allocations.filter((a: any) => a.reservationId === reservationId && a.endDate > today)).toHaveLength(0);

    // Check out via the UI; the room moves to cleaning.
    await page.reload();
    await confirmStay(page, "Check Out", "Confirm Check-Out", /checked.out/i);
    res = await api.ok("GET", `/properties/${grand.propertyId}/reservations/${reservationId}`);
    expect(res.status).toBe("checked_out");
    const post = await api.ok("GET", `/properties/${grand.propertyId}/calendar?from=${today}&to=${tomorrow}`);
    expect(post.rooms.find((r: any) => r.roomId === target.roomId).operationalStatus).toBe("cleaning");

    // A future confirmed reservation cannot be marked no-show before the property-local cutoff.
    const future = await api.ok("GET", `/properties/${grand.propertyId}/reservations?status=confirmed&sort=-arrival&limit=1`);
    const ns = await api.call("POST", `/properties/${grand.propertyId}/reservations/${future.items[0].reservationId}/no-show`, { reason: "E2E" });
    expect(ns.status).toBe(409);
    expect(ns.body.code).toBeTruthy();
  });

  test("folio: deposit, idempotent final payment, invoice, receipt, refunds, and report reconciliation", async ({ page, context }) => {
    await signInUi(page, "owner@harbor.test");
    const api = new Api(page.request, context);
    const grand = await propertyBySlug(api, "harbor-grand");
    const today = localDate(grand.timeZone);
    const report = () => api.ok("GET", `/properties/${grand.propertyId}/reports/dashboard?from=${today}&to=${today}&granularity=daily`);
    const before = await report();

    // Far-future window (the API accepts arrivals up to 550 days ahead) to avoid seeded stays.
    const offset = 300 + (Date.now() % 200);
    const arrival = localDate(grand.timeZone, offset);
    const departure = localDate(grand.timeZone, offset + 2);
    const types = await api.ok("GET", `/properties/${grand.propertyId}/room-types`);
    const r = await api.ok("POST", `/properties/${grand.propertyId}/reservations`, {
      source: "phone", arrival, departure, adults: 1,
      primaryGuest: { firstName: "Bill", lastName: `Payer${uniq()}`, email: `bill.${uniq()}@example.com` },
      roomLines: [{ roomTypeId: types.items[0].roomTypeId, quantity: 1 }],
    });
    const folio = await api.ok("GET", `/properties/${grand.propertyId}/reservations/${r.reservationId}/folio`);
    const folioId = folio.folioId;
    expect(folio.balanceDue.amountMinor).toBeGreaterThan(0);
    const currency = folio.balanceDue.currency;
    const total = folio.balanceDue.amountMinor;
    const deposit = Math.floor(total / 3);

    const pay = (amountMinor: number, key: string) =>
      api.call("POST", `/properties/${grand.propertyId}/folios/${folioId}/payments`, { amountMinor, currency, method: "cash" }, { "Idempotency-Key": key });

    const dep = await pay(deposit, `dep-${uniq()}`);
    expect(dep.status).toBe(201);

    // Final payment, replayed with the same key: one payment, same result.
    const finalKey = `final-${uniq()}`;
    const f1 = await pay(total - deposit, finalKey);
    const f2 = await pay(total - deposit, finalKey);
    expect(f1.status).toBe(201);
    expect([200, 201]).toContain(f2.status);
    expect(f2.body.paymentId).toBe(f1.body.paymentId);
    // Same key, different payload -> 409.
    expect((await pay(1, finalKey)).status).toBe(409);
    // Missing key -> rejected.
    const noKey = await api.call("POST", `/properties/${grand.propertyId}/folios/${folioId}/payments`, { amountMinor: 1, currency, method: "cash" });
    expect(noKey.status).toBeGreaterThanOrEqual(400);

    let detail = await api.ok("GET", `/properties/${grand.propertyId}/folios/${folioId}`);
    expect(detail.payments).toHaveLength(2);
    expect(detail.balanceDue.amountMinor).toBe(0);

    // Invoice and receipt documents.
    const inv = await api.call("POST", `/properties/${grand.propertyId}/folios/${folioId}/invoices`, {});
    expect(inv.status).toBe(201);
    const invoice = await api.ok("GET", `/properties/${grand.propertyId}/invoices/${inv.body.invoiceId}`);
    expect(invoice.invoiceNumber).toBeTruthy();
    expect(invoice.lines.length).toBeGreaterThan(0);
    const receiptId = f1.body.receiptId;
    expect(receiptId).toBeTruthy();
    const receipt = await api.ok("GET", `/properties/${grand.propertyId}/receipts/${receiptId}`);
    expect(receipt.receiptId ?? receiptId).toBe(receiptId);

    // Partial refund, then an over-refund is capped.
    const refundAmt = Math.floor(deposit / 2);
    const rf = await api.call("POST", `/properties/${grand.propertyId}/payments/${dep.body.paymentId}/refunds`, { amountMinor: refundAmt, currency, reason: "E2E goodwill" }, { "Idempotency-Key": `rf-${uniq()}` });
    expect(rf.status).toBe(201);
    const over = await api.call("POST", `/properties/${grand.propertyId}/payments/${dep.body.paymentId}/refunds`, { amountMinor: deposit, currency, reason: "too much" }, { "Idempotency-Key": `rf-${uniq()}` });
    expect(over.status).toBe(409);

    detail = await api.ok("GET", `/properties/${grand.propertyId}/folios/${folioId}`);
    expect(detail.refundsTotal.amountMinor).toBe(refundAmt);

    // The folio page renders the ledger.
    await useProperty(page, grand.propertyId);
    await page.goto(`/hotel/billing/${folioId}`);
    await expect(page.getByText("Cash Refunds").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Refund" }).first()).toBeVisible();

    // Reports reconcile with what was posted today.
    const afterReport = await report();
    expect(afterReport.totals.paymentsCollected.amountMinor - (before.totals.paymentsCollected?.amountMinor ?? 0)).toBe(total);
    expect(afterReport.totals.cashRefunds.amountMinor - (before.totals.cashRefunds?.amountMinor ?? 0)).toBe(refundAmt);
  });

  test("attributed consumption drives the low-stock alert; stock never goes negative", async ({ page, context }) => {
    await signInUi(page, "owner@harbor.test");
    const api = new Api(page.request, context);
    const grand = await propertyBySlug(api, "harbor-grand");
    const base = `/properties/${grand.propertyId}`;
    const sku = `E2E-${uniq()}`.slice(0, 32).toUpperCase();
    const mat = await api.ok("POST", `${base}/materials`, { sku, name: `Soap ${sku}`, baseUnit: "piece", reorderThreshold: 5 });
    const locs = await api.ok("GET", `${base}/storage-locations`);
    const dept = (await api.ok("GET", `${base}/departments`)).items[0];
    const rooms = await api.ok("GET", `${base}/rooms`);
    const loc = locs.items[0].locationId;

    const move = (body: Record<string, unknown>) => api.call("POST", `${base}/stock-movements`, { materialId: mat.materialId, ...body });
    expect((await move({ movementType: "receipt", quantity: 8, toLocationId: loc })).status).toBe(201);
    const used = await move({ movementType: "consumption", quantity: 4, fromLocationId: loc, departmentId: dept.departmentId, roomId: rooms.items[0].roomId, reason: "E2E room restock" });
    expect(used.status).toBe(201);
    expect(used.body.updatedBalances[0].quantity).toBe(4);
    expect(used.body.updatedBalances[0].isLowStock).toBe(true);

    const alerts = await api.ok("GET", `${base}/low-stock-alerts`);
    expect(alerts.items.some((a: any) => a.materialId === mat.materialId)).toBe(true);
    const history = await api.ok("GET", `${base}/stock-movements?materialId=${mat.materialId}`);
    const consumption = history.items.find((m: any) => m.movementType === "consumption");
    expect(consumption.roomId).toBe(rooms.items[0].roomId);
    expect(consumption.departmentId).toBe(dept.departmentId);

    // Over-consumption is refused and the balance is unchanged.
    const tooMuch = await move({ movementType: "consumption", quantity: 5, fromLocationId: loc, departmentId: dept.departmentId, reason: "E2E" });
    expect(tooMuch.status).toBe(409);
    const bal = await api.ok("GET", `${base}/stock-balances?materialId=${mat.materialId}`);
    expect(bal.items.find((b: any) => b.materialId === mat.materialId).quantity).toBe(4);

    // The inventory page shows the alert.
    await useProperty(page, grand.propertyId);
    await page.goto("/hotel/inventory");
    await expect(page.getByText(`Soap ${sku}`).first()).toBeVisible();
  });
});
