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

    await page.getByRole("link", { name: "Open Reservation Lookup" }).click();
    await page.waitForURL(/\/lookup/);
    const lookupSubmit = page.getByRole("button", { name: /look ?up|find/i });
    if (await lookupSubmit.isVisible().catch(() => false)) await lookupSubmit.click();
    await expect(page.getByText(bookingReference).first()).toBeVisible();
    await expect(page.getByText(/confirmed/i).first()).toBeVisible();

    // Wrong email for a real reference must not disclose the reservation.
    const api = new Api(page.request);
    const miss = await api.call("POST", "/public/reservation-lookup", { bookingReference, email: "nobody@example.com" });
    expect(miss.status).toBe(404);
  });

  test("unpublished or unknown hotel slug is not exposed", async ({ request }) => {
    const api = new Api(request);
    const r = await api.call("GET", "/public/properties/does-not-exist");
    expect(r.status).toBe(404);
    expect(r.body.code).toBeTruthy();
  });
});
