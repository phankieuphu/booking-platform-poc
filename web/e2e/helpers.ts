import { expect, type APIRequestContext, type BrowserContext, type Page } from "@playwright/test";

export const PASSWORD = "Password123!";

/** Business date `days` from today (UTC), YYYY-MM-DD. */
export function dateFromToday(days: number): string {
  const d = new Date();
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
}

/** Business date in an IANA zone (property-local "today"). */
export function localDate(timeZone: string, offsetDays = 0): string {
  const today = new Intl.DateTimeFormat("en-CA", { timeZone }).format(new Date());
  const d = new Date(`${today}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + offsetDays);
  return d.toISOString().slice(0, 10);
}

export function uniq(): string {
  return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
}

/** Thin JSON client over a Playwright request context that carries the session + CSRF cookies. */
export class Api {
  constructor(
    private readonly request: APIRequestContext,
    private readonly context?: BrowserContext,
  ) {}

  private async csrf(): Promise<string | undefined> {
    const state = this.context ? await this.context.storageState() : await this.request.storageState();
    return state.cookies.find((c) => c.name === "csrf_token")?.value;
  }

  async call<T = any>(
    method: "GET" | "POST" | "PATCH" | "DELETE",
    path: string,
    body?: unknown,
    headers: Record<string, string> = {},
  ): Promise<{ status: number; body: T }> {
    const h: Record<string, string> = { ...headers };
    if (method !== "GET") {
      const t = await this.csrf();
      if (t) h["X-CSRF-Token"] = t;
    }
    const res = await this.request.fetch(`/api/v1${path}`, {
      method,
      data: body === undefined ? undefined : body,
      headers: h,
    });
    const text = await res.text();
    let parsed: any = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = text;
    }
    return { status: res.status(), body: parsed };
  }

  async ok<T = any>(method: "GET" | "POST" | "PATCH" | "DELETE", path: string, body?: unknown, headers?: Record<string, string>): Promise<T> {
    const r = await this.call<T>(method, path, body, headers);
    expect(r.status, `${method} ${path} -> ${JSON.stringify(r.body)}`).toBeLessThan(300);
    return r.body;
  }

  async signIn(email: string, scope: "hotel" | "platform" = "hotel") {
    return this.ok("POST", "/sessions", { email, password: PASSWORD, scope });
  }
}

export async function signInUi(page: Page, email: string) {
  await page.goto("/hotel/sign-in");
  await page.getByLabel("Work email").fill(email);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: /^Sign in$/ }).click();
  await page.waitForURL("**/hotel/dashboard");
}

export async function propertyBySlug(api: Api, slug: string) {
  const list = await api.ok<{ items: Array<{ propertyId: string; slug: string; timeZone: string; currency: string }> }>("GET", "/properties");
  const p = list.items.find((i) => i.slug === slug);
  expect(p, `property ${slug} visible`).toBeTruthy();
  return p!;
}
