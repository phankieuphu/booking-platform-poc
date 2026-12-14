import React from "react";
import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { CustomerBookingExperience } from "@/components/customer/booking-experience";

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>{ui}</QueryClientProvider>,
  );
}

describe("CustomerBookingExperience", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("supports multi-room selection, preserves guest details on recoverable error, and confirms booking", async () => {
    const user = userEvent.setup();

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/public/properties/grand-harbor") {
        return new Response(
          JSON.stringify({
            propertyId: "prop-1",
            slug: "grand-harbor",
            name: "Grand Harbor Hotel",
            address: "100 Pier Way",
            currency: "USD",
            timeZone: "America/New_York",
            roomTypes: [],
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        );
      }
      if (url.startsWith("/api/v1/public/properties/grand-harbor/availability")) {
        return new Response(
          JSON.stringify({
            slug: "grand-harbor",
            arrival: "2026-12-20",
            departure: "2026-12-22",
            nights: 2,
            adults: 2,
            children: 0,
            currency: "USD",
            roomTypes: [
              {
                roomTypeId: "rt-king",
                roomTypeName: "Deluxe King",
                code: "DLX-K",
                maxOccupancy: 2,
                availableCount: 3,
                nightlyBreakdown: [
                  {
                    businessDate: "2026-12-20",
                    rate: { amountMinor: 20000, currency: "USD" },
                  },
                ],
                totalPerRoom: { amountMinor: 40000, currency: "USD" },
                amenities: ["Wi-Fi", "Harbor View"],
              },
            ],
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        );
      }
      if (
        url === "/api/v1/public/properties/grand-harbor/holds" &&
        init?.method === "POST"
      ) {
        return new Response(
          JSON.stringify({
            holdToken: "hold-tok-999",
            expiresAt: new Date(Date.now() + 10 * 60_000).toISOString(),
            arrival: "2026-12-20",
            departure: "2026-12-22",
            lines: [
              {
                roomTypeId: "rt-king",
                roomTypeName: "Deluxe King",
                quantity: 2,
                nights: 2,
                subtotal: { amountMinor: 80000, currency: "USD" },
              },
            ],
            roomSubtotal: { amountMinor: 80000, currency: "USD" },
            feesTotal: { amountMinor: 0, currency: "USD" },
            taxTotal: { amountMinor: 0, currency: "USD" },
            grandTotal: { amountMinor: 80000, currency: "USD" },
          }),
          { status: 201, headers: { "content-type": "application/json" } },
        );
      }
      if (
        url === "/api/v1/public/properties/grand-harbor/bookings" &&
        init?.method === "POST"
      ) {
        // First attempt returns a recoverable 422 error; second attempt succeeds
        const bookingCalls = fetchMock.mock.calls.filter(
          (c) => c[0] === "/api/v1/public/properties/grand-harbor/bookings",
        );
        if (bookingCalls.length === 1) {
          return new Response(
            JSON.stringify({
              status: 422,
              code: "VALIDATION_ERROR",
              detail: "Phone format invalid",
              fieldErrors: { "primaryGuest.phone": "Enter a valid phone" },
            }),
            {
              status: 422,
              headers: { "content-type": "application/problem+json" },
            },
          );
        }
        return new Response(
          JSON.stringify({
            bookingReference: "BK-7788-XYZ",
            reservationId: "res-1",
            reservationState: "confirmed",
            paymentState: "paid",
            confirmedTotal: { amountMinor: 80000, currency: "USD" },
            arrival: "2026-12-20",
            departure: "2026-12-22",
            propertyName: "Grand Harbor Hotel",
          }),
          { status: 201, headers: { "content-type": "application/json" } },
        );
      }
      return new Response("Not found", { status: 404 });
    });

    renderWithQuery(
      <CustomerBookingExperience
        slug="grand-harbor"
        initialArrival="2026-12-20"
        initialDeparture="2026-12-22"
      />,
    );

    // Wait for hotel & availability to load
    expect(await screen.findByText("Grand Harbor Hotel")).toBeInTheDocument();
    const roomSelect = await screen.findByLabelText("Rooms");
    await user.selectOptions(roomSelect, "2");

    // Proceed to hold & checkout
    await user.click(screen.getByRole("button", { name: /Continue to Checkout/i }));
    expect(await screen.findByText(/Rooms held for/i)).toBeInTheDocument();

    // Fill guest details
    await user.type(screen.getByLabelText(/First name/i), "Grace");
    await user.type(screen.getByLabelText(/Last name/i), "Hopper");
    await user.type(screen.getByLabelText(/Email address/i), "grace@example.com");

    // Submit once -> triggers recoverable 422
    await user.click(screen.getByRole("button", { name: /Confirm Booking/i }));
    expect(await screen.findByText("Enter a valid phone")).toBeInTheDocument();

    // Verify entered guest details are preserved after recoverable error
    expect(screen.getByLabelText(/First name/i)).toHaveValue("Grace");
    expect(screen.getByLabelText(/Last name/i)).toHaveValue("Hopper");
    expect(screen.getByLabelText(/Email address/i)).toHaveValue("grace@example.com");

    // Submit again -> succeeds
    await user.click(screen.getByRole("button", { name: /Confirm Booking/i }));
    await waitFor(() => {
      expect(screen.getByText("Booking Confirmed")).toBeInTheDocument();
      expect(screen.getByText("BK-7788-XYZ")).toBeInTheDocument();
    });
  });
});
