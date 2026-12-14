import { expect, test } from "@playwright/test";
import { Api, PASSWORD, propertyBySlug, signInUi, uniq } from "./helpers";

test.describe("registration, multi-property setup and restricted staff", () => {
  test("register two businesses via the portal, configure properties, and restrict a staff member", async ({ browser }) => {
    for (const n of [1, 2]) {
      const ctx = await browser.newContext();
      const page = await ctx.newPage();
      const id = uniq();
      const ownerEmail = `owner.${id}@example.com`;

      await page.goto("/hotel/register");
      await page.getByLabel("Business / brand name").fill(`E2E Hotels ${n} ${id}`);
      await page.getByLabel("Legal entity name").fill(`E2E Hotels ${n} ${id} LLC`);
      await page.getByLabel("Owner full name").fill("Owner Person");
      await page.getByLabel("Owner email").fill(ownerEmail);
      await page.getByLabel("Password").fill(PASSWORD);
      await page.getByRole("button", { name: "Create business account" }).click();
      await page.waitForURL("**/hotel/properties");

      const api = new Api(page.request, ctx);
      const me = await api.ok("GET", "/me");
      expect(me.email).toBe(ownerEmail);
      expect(me.permissions).toContain("staff.write");

      // Two properties for the new tenant.
      const p1 = await api.ok("POST", "/properties", { name: "North", slug: `north-${id}`, currency: "USD", timeZone: "America/New_York" });
      const p2 = await api.ok("POST", "/properties", { name: "South", slug: `south-${id}`, currency: "EUR", timeZone: "Europe/Paris" });

      // Receptionist assigned to North only.
      const roles = await api.ok("GET", "/tenant/roles");
      const receptionist = roles.items.find((r: any) => /recept|front/i.test(r.name));
      expect(receptionist, JSON.stringify(roles.items.map((r: any) => r.name))).toBeTruthy();
      const staffEmail = `desk.${id}@example.com`;
      await api.ok("POST", "/tenant/staff", {
        fullName: "Desk Person", email: staffEmail, password: PASSWORD,
        roleIds: [receptionist.roleId], assignedPropertyIds: [p1.propertyId],
      });

      const staffCtx = await browser.newContext();
      const staffPage = await staffCtx.newPage();
      await signInUi(staffPage, staffEmail);
      const staff = new Api(staffPage.request, staffCtx);
      expect((await staff.call("GET", `/properties/${p1.propertyId}/reservations`)).status).toBe(200);
      // Unassigned property in the same tenant is invisible.
      expect((await staff.call("GET", `/properties/${p2.propertyId}/reservations`)).status).toBe(404);
      // Receptionist cannot manage staff.
      expect((await staff.call("GET", "/tenant/staff")).status).toBe(403);
      await expect(staffPage.getByRole("link", { name: "Staff & Permissions" })).toHaveCount(0);
      await staffCtx.close();
      await ctx.close();
    }
  });

  test("housekeeping sees no billing in the UI and is refused by the API", async ({ page, context }) => {
    await signInUi(page, "housekeeping@harbor.test");
    await expect(page.getByRole("link", { name: "Folios & Billing" })).toHaveCount(0);
    const api = new Api(page.request, context);
    const grand = await propertyBySlug(api, "harbor-grand");
    expect((await api.call("GET", `/properties/${grand.propertyId}/folios`)).status).toBe(403);
  });
});

test.describe("cross-tenant isolation", () => {
  test("Harbor staff cannot reach Alpine records through the UI or direct API calls", async ({ browser }) => {
    const alpineCtx = await browser.newContext();
    const alpine = new Api(alpineCtx.request, alpineCtx);
    await alpine.signIn("owner@alpine.test");
    const chalet = await propertyBySlug(alpine, "alpine-chalet");
    const alpineRes = await alpine.ok("GET", `/properties/${chalet.propertyId}/reservations`);
    expect(alpineRes.items.length).toBeGreaterThan(0);
    const foreignReservation = alpineRes.items[0].reservationId;
    const folios = await alpine.ok("GET", `/properties/${chalet.propertyId}/folios`);
    await alpineCtx.close();

    const ctx = await browser.newContext();
    const page = await ctx.newPage();
    await signInUi(page, "owner@harbor.test");
    const harbor = new Api(page.request, ctx);

    for (const path of [
      `/properties/${chalet.propertyId}`,
      `/properties/${chalet.propertyId}/reservations`,
      `/properties/${chalet.propertyId}/reservations/${foreignReservation}`,
      `/properties/${chalet.propertyId}/calendar?from=2026-01-01&to=2026-01-08`,
      `/properties/${chalet.propertyId}/stock-balances`,
      ...(folios.items[0] ? [`/properties/${chalet.propertyId}/folios/${folios.items[0].folioId}`] : []),
    ]) {
      const r = await harbor.call("GET", path);
      expect(r.status, path).toBe(404);
    }
    // Mutations against the foreign property are refused too.
    const write = await harbor.call("POST", `/properties/${chalet.propertyId}/reservations/${foreignReservation}/cancel`, { reason: "attack" });
    expect(write.status).toBe(404);
    // Platform endpoints are not available to tenant staff.
    expect((await harbor.call("GET", "/platform/tenants")).status).toBe(401); // separate auth realm

    // UI navigation to a foreign reservation shows not-found, not data.
    await page.goto(`/hotel/reservations/${foreignReservation}`);
    await expect(page.getByText(/not found|could not|no access/i).first()).toBeVisible();
    await ctx.close();
  });

  test("CSRF is required for cookie-authenticated mutations", async ({ browser }) => {
    const ctx = await browser.newContext();
    const api = new Api(ctx.request, ctx);
    await api.signIn("owner@harbor.test");
    const r = await ctx.request.fetch("/api/v1/tenant/settings", { method: "PATCH", data: { legalName: "x" } });
    expect(r.status()).toBe(403);
    await ctx.close();
  });
});

test.describe("platform administration", () => {
  test("platform admin signs in and sees all tenants and audit history", async ({ page, context }) => {
    await page.goto("/platform/sign-in");
    await page.getByLabel("Administrator email").fill("admin@platform.local");
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: /^Sign in$/ }).click();
    await page.waitForURL("**/platform/tenants");
    for (const name of ["Harbor Hotels", "Alpine Lodges", "Sakura Stays"]) {
      await expect(page.getByText(name).first()).toBeVisible();
    }
    const api = new Api(page.request, context);
    const audit = await api.ok("GET", "/platform/audit-events?limit=5");
    expect(audit.items.length).toBeGreaterThan(0);
    // A platform session is not a tenant session.
    expect((await api.call("GET", "/properties")).status).toBeGreaterThanOrEqual(401);
  });

  test("keyboard-only sign-in works with visible focus", async ({ page }) => {
    await page.goto("/hotel/sign-in");
    await page.getByLabel("Work email").focus();
    await page.keyboard.type("frontdesk@harbor.test");
    await page.keyboard.press("Tab");
    await expect(page.getByLabel("Password")).toBeFocused();
    await page.keyboard.type(PASSWORD);
    await page.keyboard.press("Enter");
    await page.waitForURL("**/hotel/dashboard");
  });
});
