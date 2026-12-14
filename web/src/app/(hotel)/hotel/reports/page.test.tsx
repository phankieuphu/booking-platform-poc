import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import HotelReportsPage from "@/app/(hotel)/hotel/reports/page";

let searchParamsStr = "from=2026-12-01&end=2026-12-10&granularity=daily&calculation=legacy";
const replaceMock = vi.fn((url: string) => {
  const idx = url.indexOf("?");
  searchParamsStr = idx >= 0 ? url.slice(idx + 1) : "";
});

vi.mock("next/navigation", () => ({
  usePathname: () => "/hotel/reports",
  useRouter: () => ({ replace: replaceMock, push: vi.fn(), back: vi.fn(), prefetch: vi.fn() }),
  useSearchParams: () => new URLSearchParams(searchParamsStr),
}));

let mockPermissions = ["reports.read", "reports.financial"];

vi.mock("@/lib/auth/session-context", () => ({
  useSession: () => ({
    session: {
      identityId: "id-fin",
      email: "finance@harbor.test",
      fullName: "Finance User",
      tenantId: "tenant-1",
      tenantName: "Harbor Hotels",
      isPlatformAdmin: false,
      roleNames: ["Accountant"],
      permissions: mockPermissions,
      assignedProperties: [
        {
          propertyId: "prop-1",
          name: "Harbor Grand",
          slug: "harbor-grand",
          currency: "USD",
          timeZone: "America/New_York",
        },
      ],
    },
    isLoading: false,
    error: null,
    activeProperty: {
      propertyId: "prop-1",
      name: "Harbor Grand",
      slug: "harbor-grand",
      currency: "USD",
      timeZone: "America/New_York",
    },
    activePropertyId: "prop-1",
    setActivePropertyId: vi.fn(),
    refreshSession: vi.fn(),
    signOut: vi.fn(),
  }),
}));

describe("HotelReportsPage date basis and KPI definitions", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
    mockPermissions = ["reports.read", "reports.financial"];
    searchParamsStr = "from=2026-12-01&end=2026-12-10&granularity=daily&calculation=legacy";
    replaceMock.mockClear();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("requests half-open [from, end) and labels calculation version, date basis, and KPI definitions beside filters", async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation(async (url: string) => {
      const isStayNight = url.includes("calculation=stay_night");
      return new Response(
        JSON.stringify({
          propertyId: "prop-1",
          propertyName: "Harbor Grand",
          currency: "USD",
          timeZone: "America/New_York",
          from: "2026-12-01",
          to: "2026-12-09",
          end: "2026-12-10",
          granularity: "daily",
          calculation: {
            basis: isStayNight ? "stay_night" : "legacy",
            version: isStayNight ? "stay-night-v1" : "legacy-v1",
            status: isStayNight ? "preview_pending_signoff" : "approved_baseline",
            dateBasis: isStayNight ? "stay_night" : "posting_business_date",
            range: {
              from: "2026-12-01",
              toInclusive: "2026-12-09",
              endExclusive: "2026-12-10",
              requestedWith: "end",
            },
            definitions: {
              lodgingRevenue: isStayNight
                ? "Room charges attributed to realized stay nights"
                : "Posted room charges net of discounts and credits",
              adr: "Occupied-night lodging revenue / occupied room nights",
              revpar: "Lodging revenue / sellable room nights",
            },
          },
          totals: {
            occupiedRoomNights: 4,
            sellableRoomNights: 10,
            outOfServiceRoomNights: 1,
            occupancyRate: 0.4,
            lodgingRevenue: { amountMinor: 80000, currency: "USD" },
            feesTotal: { amountMinor: 5000, currency: "USD" },
            taxTotal: { amountMinor: 8000, currency: "USD" },
            paymentsCollected: { amountMinor: 93000, currency: "USD" },
            cashRefunds: { amountMinor: 0, currency: "USD" },
            adr: { amountMinor: 20000, currency: "USD" },
            revpar: { amountMinor: 8000, currency: "USD" },
            ...(isStayNight
              ? {
                  occupiedRoomRevenue: { amountMinor: 80000, currency: "USD" },
                  unoccupiedRoomRevenue: { amountMinor: 0, currency: "USD" },
                }
              : {}),
          },
          periods: [],
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    });

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={client}>
        <HotelReportsPage />
      </QueryClientProvider>,
    );

    const panel = await screen.findByTestId("report-definitions-panel");
    await waitFor(() => {
      expect(panel).toHaveTextContent("legacy-v1");
    });
    expect(panel).toHaveTextContent("Approved Baseline");
    expect(panel).toHaveTextContent("[2026-12-01, 2026-12-10)");
    expect(panel).toHaveTextContent("Posting business date");
    expect(panel).toHaveTextContent("Posted room charges net of discounts and credits");
    expect(panel).toHaveTextContent("Occupied-night lodging revenue / occupied room nights");

    // Verify request used half-open `end` instead of legacy `to`
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining("end=2026-12-10"),
      expect.anything(),
    );

    // Switching calculation basis updates URL filter
    await user.selectOptions(screen.getByLabelText(/Calculation basis/i), "stay_night");
    expect(replaceMock).toHaveBeenCalledWith(
      expect.stringContaining("calculation=stay_night"),
      expect.anything(),
    );
  });

  it("explains omitted financial metrics when caller lacks reports.financial", async () => {
    mockPermissions = ["reports.read"];
    fetchMock.mockResolvedValue(
      new Response(
        JSON.stringify({
          propertyId: "prop-1",
          propertyName: "Harbor Grand",
          currency: "USD",
          timeZone: "America/New_York",
          from: "2026-12-01",
          to: "2026-12-09",
          end: "2026-12-10",
          granularity: "daily",
          calculation: {
            basis: "legacy",
            version: "legacy-v1",
            status: "approved_baseline",
            dateBasis: "posting_business_date",
            range: {
              from: "2026-12-01",
              toInclusive: "2026-12-09",
              endExclusive: "2026-12-10",
              requestedWith: "end",
            },
            definitions: {},
          },
          totals: {
            occupiedRoomNights: 4,
            sellableRoomNights: 10,
            outOfServiceRoomNights: 0,
            occupancyRate: 0.4,
            lodgingRevenue: null,
            feesTotal: null,
            taxTotal: null,
            paymentsCollected: null,
            cashRefunds: null,
            adr: null,
            revpar: null,
          },
          periods: [],
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      ),
    );

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={client}>
        <HotelReportsPage />
      </QueryClientProvider>,
    );

    expect(
      await screen.findByTestId("report-financial-permission-note"),
    ).toHaveTextContent(/reports\.financial/i);
    expect(screen.getByText(/40\.0%/)).toBeInTheDocument();
  });
});
