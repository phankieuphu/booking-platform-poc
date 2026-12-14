import { expect, test } from "@playwright/test";
import { PASSWORD, signInUi } from "./helpers";

// Every page must load its data without an API error banner (catches contract drift such as
// query-parameter enums that the API rejects).
const HOTEL_PAGES = [
  "/hotel/dashboard", "/hotel/calendar", "/hotel/reservations", "/hotel/guests", "/hotel/properties",
  "/hotel/inventory", "/hotel/billing", "/hotel/reports", "/hotel/staff", "/hotel/settings",
];
const PLATFORM_PAGES = ["/platform/tenants", "/platform/properties", "/platform/audit", "/platform/settings"];
// Every ApiError banner renders "Code: <CODE> · Request ID: …", whatever its title.
const ERROR_TEXT = /Code: [A-Z0-9_]+ · Request ID/;

test("hotel portal pages load without API errors", async ({ page }) => {
  await signInUi(page, "owner@harbor.test");
  for (const path of HOTEL_PAGES) {
    await page.goto(path);
    await page.waitForLoadState("networkidle");
    await expect(page.getByText(ERROR_TEXT), path).toHaveCount(0);
    await expect(page.locator("main"), path).toBeVisible();
  }
  // The reservation list honours every sort option the UI offers.
  await page.goto("/hotel/reservations");
  const sort = page.getByLabel("Sort reservations");
  for (const value of await sort.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value))) {
    await sort.selectOption(value);
    await page.waitForLoadState("networkidle");
    await expect(page.getByText(ERROR_TEXT), `sort=${value}`).toHaveCount(0);
  }
});

test("platform portal pages and filters load without API errors", async ({ page }) => {
  await page.goto("/platform/sign-in");
  await page.getByLabel("Administrator email").fill("admin@platform.local");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: /^Sign in$/ }).click();
  await page.waitForURL("**/platform/tenants");
  for (const path of PLATFORM_PAGES) {
    await page.goto(path);
    await page.waitForLoadState("networkidle");
    await expect(page.getByText(ERROR_TEXT), path).toHaveCount(0);
  }
  await page.goto("/platform/tenants");
  for (const [label, attr] of [["Status", "status"], ["Sort order", "sort"]] as const) {
    const select = page.getByLabel(label);
    for (const value of await select.locator("option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value))) {
      await select.selectOption(value);
      await page.waitForLoadState("networkidle");
      await expect(page.getByText(ERROR_TEXT), `${attr}=${value}`).toHaveCount(0);
    }
  }
});
