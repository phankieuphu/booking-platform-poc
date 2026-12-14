import { defineConfig, devices } from "@playwright/test";

/**
 * Acceptance suite. Runs against a running Compose stack (`docker compose up --build`) through the
 * web origin, so every API call also exercises the Next.js /api/v1 proxy.
 *   E2E_BASE_URL   default http://localhost:3000
 *   PW_CHANNEL     e.g. "chrome" to use an installed Chrome instead of the bundled Chromium
 */
const channel = process.env.PW_CHANNEL || undefined;

export default defineConfig({
  testDir: "./e2e",
  timeout: 60_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [["list"], ["html", { open: "never", outputFolder: "playwright-report" }]],
  use: {
    baseURL: process.env.E2E_BASE_URL ?? "http://localhost:3000",
    trace: "retain-on-failure",
    channel,
  },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"], channel } },
    {
      name: "mobile",
      use: { ...devices["Pixel 7"], channel },
      // Only the customer and front-desk critical paths are re-run at phone size.
      grep: /@mobile/,
    },
  ],
});
