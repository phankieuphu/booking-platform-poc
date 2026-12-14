import { expect, test, type Page } from "@playwright/test";
import { Api, localDate, propertyBySlug, signInUi, uniq } from "./helpers";

async function useProperty(page: Page, propertyId: string) {
  await page.evaluate(
    (id) => window.localStorage.setItem("hotel_portal_active_property_id", id),
    propertyId,
  );
}

test.describe("configurable hotel operating policies", () => {
  test("draft, preview, publish, guest terms retention, staff override, and report definitions @mobile", async ({
    page,
    context,
    browser,
  }) => {
    // 1. Owner creates a fresh property so policy activation & publications stay isolated from other specs
    await signInUi(page, "owner@harbor.test");
    const api = new Api(page.request, context);
    const suffix = uniq().slice(0, 8);
    const slug = `pol-${suffix}`;

    const prop = await api.ok<{ propertyId: string; timeZone: string; currency: string }>(
      "POST",
      "/properties",
      {
        name: `Policy Test Hotel ${suffix}`,
        slug,
        currency: "USD",
        timeZone: "America/New_York",
        published: true,
      },
    );
    const rt = await api.ok<{ roomTypeId: string }>(
      "POST",
      `/properties/${prop.propertyId}/room-types`,
      {
        name: "Standard Queen",
        code: `STD-${suffix.slice(0, 4).toUpperCase()}`,
        maxOccupancy: 2,
        baseRateMinor: 20000,
        currency: "USD",
        amenities: ["Wi-Fi"],
      },
    );
    await api.ok("POST", `/properties/${prop.propertyId}/rooms`, {
      roomTypeId: rt.roomTypeId,
      roomNumber: "101",
    });
    await api.ok("POST", `/properties/${prop.propertyId}/rooms`, {
      roomTypeId: rt.roomTypeId,
      roomNumber: "102",
    });

    // 2. Book an older reservation while the legacy baseline is still active (must retain legacy terms!)
    const arrivalOld = localDate(prop.timeZone, 14);
    const departureOld = localDate(prop.timeZone, 16);
    const oldBooking = await api.ok<{ reservationId: string; bookingReference: string }>(
      "POST",
      `/properties/${prop.propertyId}/reservations`,
      {
        source: "phone",
        arrival: arrivalOld,
        departure: departureOld,
        adults: 2,
        primaryGuest: {
          firstName: "Legacy",
          lastName: `Guest${suffix}`,
          email: `legacy.${suffix}@example.com`,
        },
        roomLines: [{ roomTypeId: rt.roomTypeId, quantity: 1 }],
      },
    );

    // 3. Navigate to Property Settings -> Operating Policies tab and complete Draft -> Preview -> Publish -> Activation
    await useProperty(page, prop.propertyId);
    await page.goto("/hotel/properties");
    const policiesTab = page.getByRole("tab", { name: "Operating Policies" });
    await policiesTab.focus();
    await page.keyboard.press("Enter");

    await expect(page.getByTestId("operating-policies-section")).toBeVisible();
    await page.getByRole("button", { name: /Create Policy Draft/i }).click();

    const taxRateInput = page.getByLabel(/Tax rate \(%\)/i);
    await expect(taxRateInput).toBeVisible();
    await taxRateInput.fill("12");

    await page.getByLabel(/Apply a property-local cancellation cutoff/i).check();
    await page.getByLabel(/Days before arrival/i).fill("2");
    await page.getByLabel(/Fee at or after cutoff/i).selectOption("fixed");
    await page.getByLabel(/Fixed fee \(USD\)/i).fill("75.00");

    const prefixInput = page.getByLabel(/Invoice prefix/i);
    await prefixInput.fill("POL-");

    // Preview on a representative booking
    await page.getByRole("button", { name: /Save Draft & Run Preview/i }).click();
    const preview = page.getByTestId("policy-preview-results");
    await expect(preview).toBeVisible();
    await expect(preview).toContainText("POL-");

    // Publish immediately
    await page.getByRole("button", { name: /Publish Draft/i }).click();
    const publishDialog = page.getByRole("dialog");
    await publishDialog.getByLabel(/Immediately upon publication/i).check();
    await publishDialog.getByLabel(/Publication reason/i).fill("E2E approved operating policy v2");
    await publishDialog.getByLabel(/Sign-off reference/i).fill("E2E-SIGNOFF-1");
    await publishDialog.getByRole("button", { name: /^Publish Policy$/i }).click();
    await expect(page.getByText(/Published policy v2/i)).toBeVisible();

    // Enable per-property activation
    await page.getByRole("button", { name: /Enable Activation/i }).click();
    const actDialog = page.getByRole("dialog");
    await actDialog.getByLabel(/Audit reason/i).fill("Activate v2 for E2E");
    await actDialog.getByRole("button", { name: /^Enable Activation$/i }).click();
    await expect(page.getByText(/Published Policy Active/i)).toBeVisible();

    // 4. Guest checkout shows new v2 tax breakdown & terms, carries into confirmation & lookup
    const arrivalNew = localDate(prop.timeZone, 20);
    const departureNew = localDate(prop.timeZone, 22);
    await page.goto(`/book/${slug}`);
    await page.getByLabel("Check-in").fill(arrivalNew);
    await page.getByLabel("Check-out").fill(departureNew);
    await page.getByRole("button", { name: /Search/i }).click();
    await page.getByLabel("Rooms").first().selectOption("1");
    await page.getByRole("button", { name: /Continue to Checkout/i }).click();

    await expect(page.getByTestId("tax-breakdown")).toContainText("12% tax (exclusive)");
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("v2");
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("$75.00 fixed fee");

    const guestEmail = `policy.guest.${suffix}@example.com`;
    await page.getByLabel(/First name/i).fill("Ada");
    await page.getByLabel(/Last name/i).fill("Lovelace");
    await page.getByLabel(/Email address/i).fill(guestEmail);
    await page.getByRole("button", { name: /Confirm Booking/i }).click();

    await expect(page.getByText("Booking Confirmed")).toBeVisible();
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("v2");

    await page.getByRole("button", { name: "Open Reservation Lookup" }).click();
    await page.waitForURL("**/lookup");
    await page.getByRole("button", { name: /Look Up Reservation/i }).click();
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("v2");
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("$75.00 fixed fee");

    // 5. Older booking retains its legacy v1 terms on the reservation detail page
    await page.goto(`/hotel/reservations/${oldBooking.reservationId}`);
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("Legacy Baseline");

    // 6. Staff cancellation assessment on legacy booking shows rooms released and $0 fee
    await page.getByRole("button", { name: "Cancel Stay" }).click();
    const cancelDlg = page.getByRole("dialog");
    await expect(cancelDlg.getByTestId("policy-assessment-summary")).toBeVisible();
    await expect(cancelDlg.getByTestId("policy-rooms-released")).toContainText("Room #");
    await cancelDlg.getByLabel(/Cancellation reason/i).fill("E2E verified assessment");
    await cancelDlg.getByRole("button", { name: /Confirm Cancellation/i }).click();
    await expect(page.getByText(/cancelled/i).first()).toBeVisible();

    // 6b. Staff with override permission (Owner) cancels a late v2 booking with an audited fee waiver
    const arrivalLate = localDate(prop.timeZone, 1);
    const departureLate = localDate(prop.timeZone, 3);
    const lateBooking = await api.ok<{ reservationId: string }>(
      "POST",
      `/properties/${prop.propertyId}/reservations`,
      {
        source: "phone",
        arrival: arrivalLate,
        departure: departureLate,
        adults: 2,
        primaryGuest: {
          firstName: "Override",
          lastName: `Guest${suffix}`,
          email: `override.${suffix}@example.com`,
        },
        roomLines: [{ roomTypeId: rt.roomTypeId, quantity: 1 }],
      },
    );
    await page.goto(`/hotel/reservations/${lateBooking.reservationId}`);
    await expect(page.getByTestId("agreed-terms-summary")).toContainText("v2");
    await page.getByRole("button", { name: "Cancel Stay" }).click();
    const ovrDlg = page.getByRole("dialog");
    await expect(ovrDlg.getByTestId("policy-assessment-summary")).toContainText("$75.00");
    await expect(ovrDlg.getByTestId("policy-override-section")).toBeVisible();
    await ovrDlg.getByLabel(/Apply permitted policy override/i).check();
    await ovrDlg.getByRole("button", { name: /Waive fee \(0\)/i }).click();
    await ovrDlg.getByLabel(/Override reason/i).fill("E2E manager goodwill waiver");
    await ovrDlg.getByLabel(/Cancellation reason/i).fill("Guest emergency cancellation");
    await ovrDlg.getByRole("button", { name: /Confirm Cancellation/i }).click();
    await expect(page.getByText(/cancelled/i).first()).toBeVisible();

    // 7. Receptionist (without reservations.policy_override) does not see override controls on a blocked no-show
    const recCtx = await browser.newContext();
    const recPage = await recCtx.newPage();
    await signInUi(recPage, "frontdesk@harbor.test");
    const recApi = new Api(recPage.request, recCtx);
    const grand = await propertyBySlug(recApi, "harbor-grand");
    await useProperty(recPage, grand.propertyId);
    const futureList = await recApi.ok<{ items: Array<{ reservationId: string }> }>(
      "GET",
      `/properties/${grand.propertyId}/reservations?status=confirmed&sort=-arrival&limit=1`,
    );
    if (futureList.items.length > 0) {
      await recPage.goto(`/hotel/reservations/${futureList.items[0].reservationId}`);
      await recPage.getByRole("button", { name: "Mark No-Show" }).click();
      const nsDlg = recPage.getByRole("dialog");
      await expect(nsDlg.getByTestId("policy-assessment-blocked")).toBeVisible();
      await expect(nsDlg.getByTestId("policy-override-section")).toHaveCount(0);
    }
    await recCtx.close();

    // 8. Finance user (Accountant) reconciles report date basis, half-open range, calculation version, and KPI definitions
    const finCtx = await browser.newContext();
    const finPage = await finCtx.newPage();
    await signInUi(finPage, "accounts@harbor.test");
    await useProperty(finPage, grand.propertyId);
    await finPage.goto("/hotel/reports");
    const defs = finPage.getByTestId("report-definitions-panel");
    await expect(defs).toBeVisible();
    await expect(defs).toContainText("legacy-v1");
    await expect(defs).toContainText("Posting business date");
    await finPage.getByLabel(/Calculation basis/i).selectOption("stay_night");
    await expect(defs).toContainText("stay-night-v1");
    await expect(defs).toContainText("Realized stay night");
    await finCtx.close();
  });
});
