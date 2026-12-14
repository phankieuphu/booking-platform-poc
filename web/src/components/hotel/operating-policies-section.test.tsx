import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { OperatingPoliciesSection } from "@/components/hotel/operating-policies-section";
import { PERMISSIONS } from "@/lib/api/permissions";
import type { PolicyOverview, PolicyRules, PolicyVersion, SessionMeResponse } from "@/lib/api/types";

let mockSession: SessionMeResponse | null = null;

vi.mock("@/lib/auth/session-context", () => ({
  useSession: () => ({
    session: mockSession,
    isLoading: false,
    error: null,
    activeProperty: mockSession?.assignedProperties[0] ?? null,
    activePropertyId: mockSession?.assignedProperties[0]?.propertyId ?? null,
    setActivePropertyId: vi.fn(),
    refreshSession: vi.fn(),
    signOut: vi.fn(),
  }),
}));

const BASE_RULES: PolicyRules = {
  tax: {
    mode: "exclusive",
    rateBps: 1000,
    rounding: "per_night_half_away_from_zero",
  },
  cancellation: {
    cutoff: null,
    feeBeforeCutoff: { kind: "none" },
    feeAfterCutoff: { kind: "none" },
  },
  noShow: {
    earliestLocalTime: "23:00",
    fee: { kind: "first_night" },
  },
  invoice: {
    prefix: "INV-",
    minDigits: 6,
  },
};

const LEGACY_VERSION: PolicyVersion = {
  policyVersionId: "ver-legacy-1",
  propertyId: "prop-1",
  versionNo: 1,
  status: "published",
  state: "current",
  isLegacy: true,
  rules: BASE_RULES,
  revision: 1,
  basedOnVersionId: null,
  effectiveFrom: "2026-01-01T00:00:00Z",
  effectiveDate: null,
  publishedAt: "2026-01-01T00:00:00Z",
  publishedBy: null,
  publishReason: "Legacy baseline",
  signOffReference: null,
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

function makeSession(permissions: string[]): SessionMeResponse {
  return {
    identityId: "id-1",
    email: "owner@harbor.test",
    fullName: "Harbor Owner",
    tenantId: "tenant-1",
    tenantName: "Harbor Hotels",
    isPlatformAdmin: false,
    roleNames: ["Owner"],
    permissions,
    assignedProperties: [
      {
        propertyId: "prop-1",
        name: "Harbor Grand",
        slug: "harbor-grand",
        currency: "USD",
        timeZone: "America/New_York",
      },
    ],
  };
}

function renderSection() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <OperatingPoliciesSection
        propertyId="prop-1"
        propertyName="Harbor Grand"
        currency="USD"
        timeZone="America/New_York"
      />
    </QueryClientProvider>,
  );
}

function jsonResp(body: unknown, status = 200, contentType = "application/json") {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": contentType },
  });
}

describe("OperatingPoliciesSection", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
    mockSession = makeSession([
      PERMISSIONS.POLICIES_READ,
      PERMISSIONS.POLICIES_WRITE,
      PERMISSIONS.POLICIES_PUBLISH,
    ]);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("supports creating a draft, previewing a booking, publishing, and viewing history", async () => {
    const user = userEvent.setup();
    let draftVersion: PolicyVersion | null = null;
    const historyItems: Array<Record<string, unknown>> = [];

    const buildOverview = (): PolicyOverview => ({
      propertyId: "prop-1",
      timeZone: "America/New_York",
      activation: {
        enabled: false,
        updatedAt: "2026-12-14T10:00:00Z",
        updatedBy: null,
      },
      appliesToNewBookings: LEGACY_VERSION,
      current: LEGACY_VERSION,
      scheduled: [],
      draft: draftVersion,
      legacyVersionId: LEGACY_VERSION.policyVersionId,
      evaluatedAt: "2026-12-14T12:00:00Z",
    });

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/policies") {
        return jsonResp(buildOverview());
      }
      if (url.startsWith("/api/v1/properties/prop-1/policies/history")) {
        return jsonResp({ items: historyItems, nextCursor: null });
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts" && init?.method === "POST") {
        draftVersion = {
          ...LEGACY_VERSION,
          policyVersionId: "draft-1",
          versionNo: null,
          status: "draft",
          state: "draft",
          isLegacy: false,
          revision: 1,
          effectiveFrom: null,
          effectiveDate: null,
          publishedAt: null,
        };
        return jsonResp(draftVersion, 201);
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts/draft-1" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body));
        draftVersion = {
          ...draftVersion!,
          rules: body.rules,
          revision: draftVersion!.revision + 1,
        };
        return jsonResp(draftVersion);
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts/draft-1/preview" && init?.method === "POST") {
        return jsonResp({
          sample: {
            arrival: "2027-01-10",
            departure: "2027-01-13",
            nights: 3,
            rooms: 2,
            nightlyRate: { amountMinor: 20000, currency: "USD" },
          },
          compareTo: {
            policyVersionId: "ver-legacy-1",
            versionNo: 1,
            isLegacy: true,
            roomTotal: { amountMinor: 120000, currency: "USD" },
            taxTotal: { amountMinor: 12000, currency: "USD" },
            grandTotal: { amountMinor: 132000, currency: "USD" },
            taxBreakdown: [],
            freeCancellationUntil: null,
            cancellationFeeBeforeCutoff: { amountMinor: 0, currency: "USD" },
            cancellationFeeAfterCutoff: { amountMinor: 0, currency: "USD" },
            noShowFrom: "2027-01-11T04:00:00Z",
            noShowFee: { amountMinor: 44000, currency: "USD" },
            nextInvoiceNumber: "INV-000001",
          },
          draft: {
            policyVersionId: "draft-1",
            versionNo: null,
            isLegacy: false,
            roomTotal: { amountMinor: 120000, currency: "USD" },
            taxTotal: { amountMinor: 14400, currency: "USD" },
            grandTotal: { amountMinor: 134400, currency: "USD" },
            taxBreakdown: [
              {
                mode: "exclusive",
                rateBps: 1200,
                taxable: { amountMinor: 120000, currency: "USD" },
                tax: { amountMinor: 14400, currency: "USD" },
                unattributed: false,
              },
            ],
            freeCancellationUntil: "2027-01-09T23:00:00Z",
            cancellationFeeBeforeCutoff: { amountMinor: 0, currency: "USD" },
            cancellationFeeAfterCutoff: { amountMinor: 44800, currency: "USD" },
            noShowFrom: "2027-01-11T04:00:00Z",
            noShowFee: { amountMinor: 44800, currency: "USD" },
            nextInvoiceNumber: "HB-000001",
          },
        });
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts/draft-1/publish" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        const published: PolicyVersion = {
          ...draftVersion!,
          versionNo: 2,
          status: "published",
          state: "scheduled",
          effectiveFrom: "2027-01-01T05:00:00Z",
          effectiveDate: body.effectiveDate ?? "2027-01-01",
          publishedAt: "2026-12-14T12:05:00Z",
          publishedBy: "owner@harbor.test",
          publishReason: body.reason,
          signOffReference: body.signOffReference ?? null,
        };
        draftVersion = null;
        historyItems.unshift({
          eventId: "evt-1",
          action: "published",
          policyVersionId: published.policyVersionId,
          versionNo: 2,
          previousVersionId: "ver-legacy-1",
          previousVersionNo: 1,
          effectiveFrom: published.effectiveFrom,
          reason: body.reason,
          signOffReference: body.signOffReference ?? null,
          actorEmail: "owner@harbor.test",
          occurredAt: "2026-12-14T12:05:00Z",
        });
        return jsonResp(published);
      }
      return new Response("Not found", { status: 404 });
    });

    renderSection();

    // Overview loads with legacy baseline active
    expect(await screen.findByText(/Operating Policies — Harbor Grand/i)).toBeInTheDocument();
    expect(screen.getByText(/Per-property activation is off/i)).toBeInTheDocument();

    // Create draft
    await user.click(screen.getByRole("button", { name: /Create Policy Draft/i }));
    const taxInput = await screen.findByLabelText(/Tax rate \(%\)/i);
    expect(taxInput).toHaveValue("10");

    // Edit tax rate and invoice prefix
    await user.clear(taxInput);
    await user.type(taxInput, "12");
    const prefixInput = screen.getByLabelText(/Invoice prefix/i);
    await user.clear(prefixInput);
    await user.type(prefixInput, "HB-");

    // Save draft & run representative booking preview
    await user.click(screen.getByRole("button", { name: /Save Draft & Run Preview/i }));
    const previewBox = await screen.findByTestId("policy-preview-results");
    expect(previewBox).toHaveTextContent("$1,344.00");
    expect(previewBox).toHaveTextContent("HB-000001");

    // Publish draft
    await user.click(screen.getByRole("button", { name: /Publish Draft/i }));
    await user.type(screen.getByLabelText(/Publication reason/i), "Approved 2027 tax update");
    await user.type(screen.getByLabelText(/Sign-off reference/i), "FIN-2027-01");
    await user.click(screen.getByRole("button", { name: /^Publish Policy$/i }));

    expect(await screen.findByText(/Published policy v2/i)).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByText("Approved 2027 tax update")).toBeInTheDocument();
    });
  });

  it("recovers from 409 STALE_REVISION without losing the user's edited fields", async () => {
    const user = userEvent.setup();
    let serverRevision = 2;
    const serverDraft: PolicyVersion = {
      ...LEGACY_VERSION,
      policyVersionId: "draft-concurrent",
      versionNo: null,
      status: "draft",
      state: "draft",
      isLegacy: false,
      revision: 1,
      effectiveFrom: null,
      effectiveDate: null,
      publishedAt: null,
    };
    let overviewCalls = 0;

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/policies") {
        overviewCalls += 1;
        const currentDraft: PolicyVersion = {
          ...serverDraft,
          revision: overviewCalls === 1 ? 1 : serverRevision,
          rules:
            overviewCalls === 1
              ? BASE_RULES
              : {
                  ...BASE_RULES,
                  invoice: { prefix: "OTHER-", minDigits: 6 },
                },
        };
        return jsonResp({
          propertyId: "prop-1",
          timeZone: "America/New_York",
          activation: { enabled: false, updatedAt: "2026-12-14T10:00:00Z", updatedBy: null },
          appliesToNewBookings: LEGACY_VERSION,
          current: LEGACY_VERSION,
          scheduled: [],
          draft: currentDraft,
          legacyVersionId: LEGACY_VERSION.policyVersionId,
          evaluatedAt: "2026-12-14T12:00:00Z",
        });
      }
      if (url.startsWith("/api/v1/properties/prop-1/policies/history")) {
        return jsonResp({ items: [], nextCursor: null });
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts/draft-concurrent" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body));
        if (body.revision < serverRevision) {
          return jsonResp(
            {
              status: 409,
              code: "STALE_REVISION",
              detail: "the draft was changed by someone else; reload it and reapply your edits",
              currentRevision: serverRevision,
            },
            409,
            "application/problem+json",
          );
        }
        serverRevision = body.revision + 1;
        return jsonResp({
          ...serverDraft,
          rules: body.rules,
          revision: serverRevision,
        });
      }
      return new Response("Not found", { status: 404 });
    });

    renderSection();

    const taxInput = await screen.findByLabelText(/Tax rate \(%\)/i);
    await user.clear(taxInput);
    await user.type(taxInput, "15");

    // Save triggers 409 STALE_REVISION
    await user.click(screen.getByRole("button", { name: /^Save Draft$/i }));
    const conflictBanner = await screen.findByTestId("stale-revision-banner");
    expect(conflictBanner).toHaveTextContent(/Concurrent edit conflict/i);
    expect(conflictBanner).toHaveTextContent(/revision 2/i);

    // User's edited tax value is still intact!
    expect(screen.getByLabelText(/Tax rate \(%\)/i)).toHaveValue("15");

    // Reload latest & keep my edits -> rebases to revision 2 while preserving "15"
    await user.click(screen.getByRole("button", { name: /Reload latest & keep my edits/i }));
    await waitFor(() => {
      expect(screen.getByTestId("stale-revision-banner")).toHaveTextContent(/Rebased onto server revision 2/i);
    });
    expect(screen.getByLabelText(/Tax rate \(%\)/i)).toHaveValue("15");

    // Saving again succeeds on revision 2 -> 3
    await user.click(screen.getByRole("button", { name: /^Save Draft$/i }));
    expect(await screen.findByText(/Draft saved \(revision 3\)/i)).toBeInTheDocument();
  });

  it("hides draft and publish controls for users with read-only policies.read permission", async () => {
    mockSession = makeSession([PERMISSIONS.POLICIES_READ]);

    fetchMock.mockImplementation(async (url: string) => {
      if (url === "/api/v1/properties/prop-1/policies") {
        return jsonResp({
          propertyId: "prop-1",
          timeZone: "America/New_York",
          activation: { enabled: false, updatedAt: "2026-12-14T10:00:00Z", updatedBy: null },
          appliesToNewBookings: LEGACY_VERSION,
          current: LEGACY_VERSION,
          scheduled: [],
          draft: null,
          legacyVersionId: LEGACY_VERSION.policyVersionId,
          evaluatedAt: "2026-12-14T12:00:00Z",
        });
      }
      if (url.startsWith("/api/v1/properties/prop-1/policies/history")) {
        return jsonResp({ items: [], nextCursor: null });
      }
      return new Response("Not found", { status: 404 });
    });

    renderSection();

    expect(await screen.findByText(/Read-only access/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Create Policy Draft/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Enable Activation/i })).not.toBeInTheDocument();
  });

  it("preserves character-by-character numeric typing in fee inputs and blocks invalid numeric saves", async () => {
    const user = userEvent.setup();
    let lastPatchedRules: PolicyRules | null = null;
    let draftVersion: PolicyVersion = {
      ...LEGACY_VERSION,
      policyVersionId: "draft-typing",
      versionNo: null,
      status: "draft",
      state: "draft",
      isLegacy: false,
      revision: 1,
      effectiveFrom: null,
      effectiveDate: null,
      publishedAt: null,
    };

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/policies") {
        return jsonResp({
          propertyId: "prop-1",
          timeZone: "America/New_York",
          activation: { enabled: false, updatedAt: "2026-12-14T10:00:00Z", updatedBy: null },
          appliesToNewBookings: LEGACY_VERSION,
          current: LEGACY_VERSION,
          scheduled: [],
          draft: draftVersion,
          legacyVersionId: LEGACY_VERSION.policyVersionId,
          evaluatedAt: "2026-12-14T12:00:00Z",
        });
      }
      if (url.startsWith("/api/v1/properties/prop-1/policies/history")) {
        return jsonResp({ items: [], nextCursor: null });
      }
      if (url === "/api/v1/properties/prop-1/policies/drafts/draft-typing" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body));
        lastPatchedRules = body.rules;
        draftVersion = { ...draftVersion, rules: body.rules, revision: draftVersion.revision + 1 };
        return jsonResp(draftVersion);
      }
      return new Response("Not found", { status: 404 });
    });

    renderSection();

    const taxInput = await screen.findByLabelText(/Tax rate \(%\)/i);
    // Invalid tax rate shows inline validation and disables Save Draft
    await user.clear(taxInput);
    await user.type(taxInput, "150");
    expect(screen.getByText(/Enter a valid percentage between 0 and 100/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Save Draft$/i })).toBeDisabled();

    // Fix tax rate to 12.25%
    await user.clear(taxInput);
    await user.type(taxInput, "12.25");

    // Enable cutoff and enter multi-digit decimal fixed fee and percent fee character by character
    await user.click(screen.getByLabelText(/Apply a property-local cancellation cutoff/i));
    await user.selectOptions(screen.getByLabelText(/Fee before cutoff/i), "percent_of_room_total");
    const pctInput = screen.getByLabelText(/Percentage of room total \(%\)/i);
    await user.clear(pctInput);
    await user.type(pctInput, "12.05");
    expect(pctInput).toHaveValue("12.05");

    await user.selectOptions(screen.getByLabelText(/Fee at or after cutoff/i), "fixed");
    const fixedInput = screen.getByLabelText(/Fixed fee \(USD\)/i);
    await user.clear(fixedInput);
    await user.type(fixedInput, "75.50");
    expect(fixedInput).toHaveValue("75.50");

    const saveBtn = screen.getByRole("button", { name: /^Save Draft$/i });
    expect(saveBtn).toBeEnabled();
    await user.click(saveBtn);

    expect(await screen.findByText(/Draft saved \(revision 2\)/i)).toBeInTheDocument();
    expect(lastPatchedRules).toMatchObject({
      tax: { rateBps: 1225 },
      cancellation: {
        feeBeforeCutoff: { kind: "percent_of_room_total", bps: 1205 },
        feeAfterCutoff: { kind: "fixed", amountMinor: 7550 },
      },
    });
  });
});
