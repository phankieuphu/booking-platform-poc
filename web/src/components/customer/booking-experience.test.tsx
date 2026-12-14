import React from "react";
import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { CustomerBookingExperience } from "@/components/customer/booking-experience";

const pushMock = vi.fn();
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: pushMock, replace: vi.fn(), back: vi.fn(), prefetch: vi.fn() }),
}));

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

  type BookingReply = { status: number; body: Record<string, unknown> };

  // Minimal API stub for a single-room checkout that ends in the given booking/payment replies.
  function stubCheckout(booking: BookingReply, operation?: Record<string, unknown>, lookup?: Record<string, unknown>) {
    const json = (body: unknown, status = 200, type = "application/json") =>
      new Response(JSON.stringify(body), { status, headers: { "content-type": type } });
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/public/properties/grand-harbor") {
        return json({ propertyId: "prop-1", slug: "grand-harbor", name: "Grand Harbor Hotel", currency: "USD", timeZone: "UTC", roomTypes: [] });
      }
      if (url.startsWith("/api/v1/public/properties/grand-harbor/availability")) {
        return json({
          slug: "grand-harbor", arrival: "2026-12-20", departure: "2026-12-22", nights: 2, adults: 2, children: 0, currency: "USD",
          roomTypes: [{ roomTypeId: "rt-king", roomTypeName: "Deluxe King", code: "DLX-K", maxOccupancy: 2, availableCount: 1,
            nightlyBreakdown: [], totalPerRoom: { amountMinor: 40000, currency: "USD" }, amenities: [] }],
        });
      }
      if (url === "/api/v1/public/properties/grand-harbor/holds" && init?.method === "POST") {
        return json({
          holdToken: "hold-tok", expiresAt: new Date(Date.now() + 600_000).toISOString(), arrival: "2026-12-20", departure: "2026-12-22",
          lines: [{ roomTypeId: "rt-king", roomTypeName: "Deluxe King", quantity: 1, nights: 2, subtotal: { amountMinor: 40000, currency: "USD" } }],
          roomSubtotal: { amountMinor: 40000, currency: "USD" }, feesTotal: { amountMinor: 0, currency: "USD" },
          taxTotal: { amountMinor: 0, currency: "USD" }, grandTotal: { amountMinor: 40000, currency: "USD" },
        }, 201);
      }
      if (url === "/api/v1/public/properties/grand-harbor/bookings" && init?.method === "POST") {
        return json(booking.body, booking.status);
      }
      if (url === "/api/v1/public/payment-operations/op-1" && operation) {
        return json(operation);
      }
      if (url === "/api/v1/public/reservation-lookup" && init?.method === "POST" && lookup) {
        return json(lookup);
      }
      return new Response("Not found", { status: 404 });
    });
  }

  const committed = {
    bookingReference: "BK-ASYNC-1", reservationId: "res-1", reservationState: "confirmed",
    confirmedTotal: { amountMinor: 40000, currency: "USD" }, arrival: "2026-12-20", departure: "2026-12-22",
    propertyName: "Grand Harbor Hotel", operationId: "op-1", statusUrl: "/api/v1/public/payment-operations/op-1",
  };

  async function checkout() {
    const user = userEvent.setup();
    renderWithQuery(<CustomerBookingExperience slug="grand-harbor" initialArrival="2026-12-20" initialDeparture="2026-12-22" />);
    await user.selectOptions(await screen.findByLabelText("Rooms"), "1");
    await user.click(screen.getByRole("button", { name: /Continue to Checkout/i }));
    await screen.findByText(/Rooms held for/i);
    await user.type(screen.getByLabelText(/First name/i), "Grace");
    await user.type(screen.getByLabelText(/Last name/i), "Hopper");
    await user.type(screen.getByLabelText(/Email address/i), "grace@example.com");
    await user.click(screen.getByRole("button", { name: /Confirm Booking/i }));
    return user;
  }

  it("shows the final paid state after an asynchronous approval", async () => {
    stubCheckout(
      { status: 202, body: { ...committed, paymentState: "pending" } },
      { operationId: "op-1", statusUrl: committed.statusUrl, status: "succeeded" },
      { bookingReference: "BK-ASYNC-1", reservationState: "confirmed", paymentState: "paid" },
    );
    await checkout();
    expect(await screen.findByText("BK-ASYNC-1")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByTestId("payment-outcome")).toHaveAttribute("data-outcome", "succeeded"));
    await waitFor(() => expect(screen.getByText(/^paid$/i)).toBeInTheDocument());
    expect(screen.queryByText(/^pending$/i)).not.toBeInTheDocument();
  });

  it("keeps the booking reference and reports the decline after an asynchronous decline", async () => {
    stubCheckout(
      { status: 202, body: { ...committed, paymentState: "pending" } },
      { operationId: "op-1", statusUrl: committed.statusUrl, status: "failed", error: { status: 402, code: "PAYMENT_DECLINED", detail: "Card declined by simulator." } },
      { bookingReference: "BK-ASYNC-1", reservationState: "confirmed", paymentState: "unpaid" },
    );
    await checkout();
    expect(await screen.findByText("BK-ASYNC-1")).toBeInTheDocument();
    const notice = await screen.findByRole("alert");
    expect(notice).toHaveTextContent(/Payment not completed/);
    expect(notice).toHaveTextContent(/Card declined by simulator/);
    expect(screen.getByText("BK-ASYNC-1")).toBeInTheDocument();
  });

  it("reports a synchronous decline instead of a plain confirmation", async () => {
    stubCheckout({ status: 201, body: { ...committed, bookingReference: "BK-SYNC-1", statusUrl: committed.statusUrl, paymentState: "failed", paymentFailureCode: "card_declined" } });
    await checkout();
    expect(await screen.findByText("BK-SYNC-1")).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent(/declined \(card_declined\)/);
  });

  it("hands the lookup details over without putting them in the URL", async () => {
    stubCheckout({ status: 201, body: { ...committed, operationId: null, statusUrl: null, paymentState: "unpaid" } });
    const user = await checkout();
    await screen.findByText("BK-ASYNC-1");
    await user.click(screen.getByRole("button", { name: "Open Reservation Lookup" }));
    expect(pushMock).toHaveBeenCalledWith("/lookup");
    expect(JSON.parse(window.sessionStorage.getItem("hotel.lookupPrefill")!)).toEqual({ bookingReference: "BK-ASYNC-1", email: "grace@example.com" });
  });

  it("shows tax breakdown and agreed cancellation/no-show terms before checkout and carries them into confirmation", async () => {
    const user = userEvent.setup();
    const agreedTerms = {
      policyVersionId: "ver-2",
      versionNo: 2,
      legacy: false,
      timeZone: "America/New_York",
      tax: { mode: "exclusive", rateBps: 1200, rounding: "per_night_half_away_from_zero" },
      cancellation: {
        cutoff: { daysBeforeArrival: 1, localTime: "18:00" },
        feeBeforeCutoff: { kind: "none" },
        feeAfterCutoff: { kind: "first_night" },
      },
      noShow: { earliestLocalTime: "23:00", fee: { kind: "first_night" } },
      freeCancellationUntil: "2026-12-19T23:00:00Z",
      noShowFrom: "2026-12-21T04:00:00Z",
    };
    const taxBreakdown = [
      {
        mode: "exclusive",
        rateBps: 1200,
        taxable: { amountMinor: 40000, currency: "USD" },
        tax: { amountMinor: 4800, currency: "USD" },
        unattributed: false,
      },
    ];

    const json = (body: unknown, status = 200) =>
      new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/public/properties/grand-harbor") {
        return json({ propertyId: "prop-1", slug: "grand-harbor", name: "Grand Harbor Hotel", currency: "USD", timeZone: "America/New_York", roomTypes: [] });
      }
      if (url.startsWith("/api/v1/public/properties/grand-harbor/availability")) {
        return json({
          slug: "grand-harbor", arrival: "2026-12-20", departure: "2026-12-22", nights: 2, adults: 2, children: 0, currency: "USD",
          roomTypes: [{ roomTypeId: "rt-king", roomTypeName: "Deluxe King", code: "DLX-K", maxOccupancy: 2, availableCount: 1,
            nightlyBreakdown: [], totalPerRoom: { amountMinor: 40000, currency: "USD" }, amenities: [] }],
        });
      }
      if (url === "/api/v1/public/properties/grand-harbor/holds" && init?.method === "POST") {
        return json({
          holdToken: "hold-terms-1", expiresAt: new Date(Date.now() + 600_000).toISOString(), arrival: "2026-12-20", departure: "2026-12-22",
          lines: [{ roomTypeId: "rt-king", roomTypeName: "Deluxe King", quantity: 1, nights: 2, subtotal: { amountMinor: 40000, currency: "USD" } }],
          roomSubtotal: { amountMinor: 40000, currency: "USD" }, feesTotal: { amountMinor: 0, currency: "USD" },
          taxTotal: { amountMinor: 4800, currency: "USD" }, grandTotal: { amountMinor: 44800, currency: "USD" },
          taxBreakdown,
          policy: agreedTerms,
        }, 201);
      }
      if (url === "/api/v1/public/properties/grand-harbor/bookings" && init?.method === "POST") {
        return json({
          bookingReference: "BK-TERMS-2", reservationId: "res-2", reservationState: "confirmed", paymentState: "paid",
          confirmedTotal: { amountMinor: 44800, currency: "USD" }, arrival: "2026-12-20", departure: "2026-12-22",
          propertyName: "Grand Harbor Hotel", policyVersionId: "ver-2", agreedTerms, taxBreakdown,
        }, 201);
      }
      return new Response("Not found", { status: 404 });
    });

    renderWithQuery(<CustomerBookingExperience slug="grand-harbor" initialArrival="2026-12-20" initialDeparture="2026-12-22" />);
    await user.selectOptions(await screen.findByLabelText("Rooms"), "1");
    await user.click(screen.getByRole("button", { name: /Continue to Checkout/i }));

    // Before checkout: tax breakdown and cancellation/no-show terms are visible
    expect(await screen.findByTestId("tax-breakdown")).toHaveTextContent("12% tax (exclusive)");
    expect(screen.getByTestId("tax-breakdown")).toHaveTextContent("$48.00");
    const preTerms = screen.getByTestId("agreed-terms-summary");
    expect(preTerms).toHaveTextContent("v2");
    expect(preTerms).toHaveTextContent(/Free cancellation before/i);
    expect(preTerms).toHaveTextContent(/First night's room and tax per room/i);

    // Complete checkout -> terms & tax breakdown carry into confirmation
    await user.type(screen.getByLabelText(/First name/i), "Grace");
    await user.type(screen.getByLabelText(/Last name/i), "Hopper");
    await user.type(screen.getByLabelText(/Email address/i), "grace@example.com");
    await user.click(screen.getByRole("button", { name: /Confirm Booking/i }));

    expect(await screen.findByText("BK-TERMS-2")).toBeInTheDocument();
    expect(screen.getByTestId("tax-breakdown")).toHaveTextContent("$48.00");
    expect(screen.getByTestId("agreed-terms-summary")).toHaveTextContent("v2");
    expect(screen.getByTestId("agreed-terms-summary")).toHaveTextContent(/Free cancellation before/i);
  });
});
