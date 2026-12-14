import { expect, test } from "@playwright/test";
import { Api, dateFromToday, uniq } from "./helpers";

test.describe("customer booking portal", () => {
  test("multi-room booking with simulated payment, then reservation lookup @mobile", async ({ page }, info) => {
    // Distinct far-future window per project/run so reruns do not exhaust inventory.
    const offset = 120 + (Date.now() % 150) + (info.project.name === "mobile" ? 3 : 0);
    const arrival = dateFromToday(offset);
    const departure = dateFromToday(offset + 2);
    const email = `guest.${uniq()}@example.com`;

    await page.goto(`/book/harbor-grand`);
    await page.getByLabel("Check-in").fill(arrival);
    await page.getByLabel("Check-out").fill(departure);
    await page.getByLabel("Adults").fill("2");
    await page.getByRole("button", { name: "Search availability" }).click();

    // Select rooms from two different room types (multi-room).
    const qty = page.getByLabel("Rooms");
    await expect(qty.first()).toBeEnabled();
    const count = await qty.count();
    expect(count).toBeGreaterThanOrEqual(2);
    let selected = 0;
    for (let i = 0; i < count && selected < 2; i++) {
      if (await qty.nth(i).isEnabled()) {
        await qty.nth(i).selectOption("1");
        selected++;
      }
    }
    expect(selected).toBe(2);

    await page.getByRole("button", { name: "Continue to Checkout" }).click();
    await page.getByLabel("First name").fill("Ada");
    await page.getByLabel("Last name").fill("Lovelace");
    await page.getByLabel("Email address").fill(email);
    await page.getByRole("button", { name: /^Confirm Booking/ }).click();

    const label = page.getByText("Booking Reference", { exact: true });
    await expect(label).toBeVisible();
    const bookingReference = (await label.locator("xpath=following-sibling::*[1]").textContent())!.trim();
    expect(bookingReference.length).toBeGreaterThanOrEqual(6);

    await page.getByRole("button", { name: "Open Reservation Lookup" }).click();
    await page.waitForURL(/\/lookup$/);
    // The reference and email are handed over without appearing in the URL.
    expect(page.url()).not.toContain(email);
    expect(page.url()).not.toContain(bookingReference);
    const lookupSubmit = page.getByRole("button", { name: /look ?up|find/i });
    if (await lookupSubmit.isVisible().catch(() => false)) await lookupSubmit.click();
    await expect(page.getByText(bookingReference).first()).toBeVisible();
    await expect(page.getByText(/confirmed/i).first()).toBeVisible();

    // Wrong email for a real reference must not disclose the reservation.
    const api = new Api(page.request);
    const miss = await api.call("POST", "/public/reservation-lookup", { bookingReference, email: "nobody@example.com" });
    expect(miss.status).toBe(404);
  });

  for (const [token, outcome, state] of [
    ["sim_async_approve", "succeeded", /^paid$/i],
    ["sim_async_decline", "failed", /^(unpaid|failed)$/i],
  ] as const) {
    test(`asynchronous payment ${outcome} keeps the booking reference and shows the final outcome (${token})`, async ({ page }, info) => {
      const offset = 300 + (Date.now() % 150) + (token === "sim_async_decline" ? 5 : 0) + (info.project.name === "mobile" ? 3 : 0);
      await page.goto(`/book/harbor-grand`);
      await page.getByLabel("Check-in").fill(dateFromToday(offset));
      await page.getByLabel("Check-out").fill(dateFromToday(offset + 1));
      await page.getByLabel("Adults").fill("1");
      await page.getByRole("button", { name: "Search availability" }).click();
      const qty = page.getByLabel("Rooms");
      await expect(qty.first()).toBeEnabled();
      await qty.first().selectOption("1");
      await page.getByRole("button", { name: "Continue to Checkout" }).click();
      await page.getByLabel("First name").fill("Async");
      await page.getByLabel("Last name").fill(outcome);
      await page.getByLabel("Email address").fill(`async.${uniq()}@example.com`);
      await page.getByLabel("Simulator test token").selectOption(token);
      await page.getByRole("button", { name: /^Confirm Booking/ }).click();

      const label = page.getByText("Booking Reference", { exact: true });
      await expect(label).toBeVisible();
      const reference = (await label.locator("xpath=following-sibling::*[1]").textContent())!.trim();
      expect(reference.length).toBeGreaterThanOrEqual(6);
      // The worker settles the payment; the confirmation updates in place.
      await expect(page.getByTestId("payment-outcome")).toHaveAttribute("data-outcome", outcome, { timeout: 20_000 });
      await expect(page.getByText("Booking Reference", { exact: true })).toBeVisible();
      await expect(page.getByText(reference)).toBeVisible();
      if (outcome === "failed") await expect(page.getByTestId("payment-outcome")).toContainText("Payment not completed");
      await expect(page.locator("dd").getByText(state)).toBeVisible();
    });
  }

  test("unpublished or unknown hotel slug is not exposed", async ({ request }) => {
    const api = new Api(request);
    const r = await api.call("GET", "/public/properties/does-not-exist");
    expect(r.status).toBe(404);
    expect(r.body.code).toBeTruthy();
  });
});
