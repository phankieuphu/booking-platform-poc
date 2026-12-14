import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import ReservationLookupPage from "@/app/(customer)/lookup/page";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), back: vi.fn(), prefetch: vi.fn() }),
}));

describe("ReservationLookupPage agreed terms", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("displays agreed cancellation, no-show, and tax terms in reservation lookup", async () => {
    const user = userEvent.setup();
    fetchMock.mockResolvedValue(
      new Response(
        JSON.stringify({
          bookingReference: "HB-2027-001",
          propertyName: "Harbor Grand",
          propertySlug: "harbor-grand",
          reservationState: "confirmed",
          paymentState: "paid",
          arrival: "2027-03-10",
          departure: "2027-03-12",
          guestName: "Ada Lovelace",
          roomSummary: [{ roomTypeName: "Deluxe King", quantity: 2 }],
          confirmedTotal: { amountMinor: 88000, currency: "USD" },
          balanceDue: { amountMinor: 0, currency: "USD" },
          taxTotal: { amountMinor: 8000, currency: "USD" },
          agreedTerms: {
            policyVersionId: "ver-2",
            versionNo: 2,
            legacy: false,
            timeZone: "America/New_York",
            tax: {
              mode: "exclusive",
              rateBps: 1000,
              rounding: "per_night_half_away_from_zero",
            },
            cancellation: {
              cutoff: { daysBeforeArrival: 1, localTime: "18:00" },
              feeBeforeCutoff: { kind: "none" },
              feeAfterCutoff: { kind: "first_night" },
            },
            noShow: {
              earliestLocalTime: "23:00",
              fee: { kind: "first_night" },
            },
            freeCancellationUntil: "2027-03-09T23:00:00Z",
            noShowFrom: "2027-03-11T04:00:00Z",
          },
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      ),
    );

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={client}>
        <ReservationLookupPage />
      </QueryClientProvider>,
    );

    await user.type(screen.getByLabelText(/Booking reference/i), "HB-2027-001");
    await user.type(screen.getByLabelText(/Guest email/i), "ada@example.com");
    await user.click(screen.getByRole("button", { name: /Look Up Reservation/i }));

    await waitFor(() => {
      expect(screen.getByTestId("agreed-terms-summary")).toBeInTheDocument();
    });
    const terms = screen.getByTestId("agreed-terms-summary");
    expect(terms).toHaveTextContent("v2");
    expect(terms).toHaveTextContent("America/New_York");
    expect(terms).toHaveTextContent(/Free cancellation before/i);
    expect(terms).toHaveTextContent(/First night's room and tax per room/i);
    expect(screen.getByText("$80.00")).toBeInTheDocument();
  });
});
