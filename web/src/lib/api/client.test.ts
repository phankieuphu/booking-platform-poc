import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, pollAsyncOperation } from "@/lib/api/client";
import { ApiError } from "@/lib/api/problem";

describe("API client contract compliance", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
    document.cookie = "csrf_token=test-csrf-123";
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("attaches X-CSRF-Token and Idempotency-Key on mutating payment requests", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          paymentId: "pay-1",
          folioId: "fol-1",
          amount: { amountMinor: 10000, currency: "USD" },
          refundedTotal: { amountMinor: 0, currency: "USD" },
          method: "card_terminal",
          status: "captured",
          createdAt: "2026-12-14T06:00:00Z",
        }),
        {
          status: 201,
          headers: { "content-type": "application/json" },
        },
      ),
    );

    const res = await api.recordPayment(
      "prop-1",
      "fol-1",
      { amountMinor: 10000, currency: "USD", method: "card_terminal" },
      "idem-key-001",
    );

    expect(res.status).toBe(201);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/properties/prop-1/folios/fol-1/payments");
    expect(init.credentials).toBe("include");
    expect(init.headers["X-CSRF-Token"]).toBe("test-csrf-123");
    expect(init.headers["Idempotency-Key"]).toBe("idem-key-001");
  });

  it("parses application/problem+json into ApiError with normalized fieldErrors and recovery strategy", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          status: 409,
          code: "HOLD_EXPIRED",
          detail: "The inventory hold has expired.",
          requestId: "req-abc-123",
          fieldErrors: [{ field: "holdToken", message: "Hold token expired" }],
        }),
        {
          status: 409,
          headers: { "content-type": "application/problem+json" },
        },
      ),
    );

    await expect(
      api.createPublicBooking(
        "grand-harbor",
        {
          holdToken: "tok_expired",
          primaryGuest: {
            firstName: "Ada",
            lastName: "Lovelace",
            email: "ada@example.com",
          },
        },
        "chk-key-1",
      ),
    ).rejects.toSatisfy((err: unknown) => {
      expect(err).toBeInstanceOf(ApiError);
      const apiErr = err as ApiError;
      expect(apiErr.status).toBe(409);
      expect(apiErr.code).toBe("HOLD_EXPIRED");
      expect(apiErr.requestId).toBe("req-abc-123");
      expect(apiErr.recovery).toBe("recheck_availability");
      expect(apiErr.requiresStateRefresh).toBe(true);
      expect(apiErr.fieldErrors.holdToken).toBe("Hold token expired");
      return true;
    });
  });

  it("polls 202 async operations until succeeded", async () => {
    fetchMock
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            operationId: "op-1",
            statusUrl: "/api/v1/payments/operations/op-1",
            status: "processing",
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            operationId: "op-1",
            statusUrl: "/api/v1/payments/operations/op-1",
            status: "succeeded",
          }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      );

    const final = await pollAsyncOperation("/api/v1/payments/operations/op-1", {
      intervalMs: 1,
      maxAttempts: 5,
    });
    expect(final.status).toBe("succeeded");
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
