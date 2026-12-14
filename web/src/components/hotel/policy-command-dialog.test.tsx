import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { PolicyCommandDialog } from "@/components/hotel/policy-command-dialog";
import type { PolicyAssessment } from "@/lib/api/types";

vi.mock("@/lib/auth/session-context", () => ({
  useSession: () => ({
    session: {
      identityId: "id-1",
      email: "manager@harbor.test",
      fullName: "Hotel Manager",
      tenantId: "tenant-1",
      tenantName: "Harbor Hotels",
      isPlatformAdmin: false,
      roleNames: ["Manager"],
      permissions: ["reservations.read", "reservations.write", "reservations.policy_override"],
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
    activeProperty: null,
    activePropertyId: "prop-1",
    setActivePropertyId: vi.fn(),
    refreshSession: vi.fn(),
    signOut: vi.fn(),
  }),
}));

const BASE_ASSESSMENT: PolicyAssessment = {
  action: "cancel",
  reservationId: "res-1",
  reservationStatus: "confirmed",
  allowed: true,
  blockedBy: null,
  policyVersionId: "ver-2",
  versionNo: 2,
  isLegacy: false,
  evaluatedAt: "2027-02-09T23:30:00Z",
  timeZone: "America/New_York",
  cutoffAt: "2027-02-09T23:00:00Z",
  beforeCutoff: false,
  fee: {
    kind: "fixed",
    method: "fee_charge",
    amount: { amountMinor: 15000, currency: "USD" },
  },
  estimatedCredits: { amountMinor: 40000, currency: "USD" },
  estimatedBalanceAfter: { amountMinor: -10000, currency: "USD" },
  roomsReleased: [
    {
      roomId: "room-101",
      roomNumber: "101",
      startDate: "2027-02-10",
      endDate: "2027-02-12",
    },
  ],
  override: {
    permitted: true,
    cutoffOverridable: true,
    feeReducible: true,
  },
};

function jsonResp(body: unknown, status = 200, contentType = "application/json") {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": contentType },
  });
}

function renderDialog(props: Partial<React.ComponentProps<typeof PolicyCommandDialog>> = {}) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={client}>
      <PolicyCommandDialog
        open
        onOpenChange={vi.fn()}
        action="cancel"
        propertyId="prop-1"
        reservationId="res-1"
        bookingReference="HB-9001"
        onCompleted={vi.fn()}
        {...props}
      />
    </QueryClientProvider>,
  );
}

describe("PolicyCommandDialog", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("displays cutoff, estimated fee, deposit note, rooms released, and enforces override reason", async () => {
    const user = userEvent.setup();
    const onCompleted = vi.fn();
    let submittedPayload: Record<string, unknown> | null = null;

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/reservations/res-1/policy-assessment?action=cancel") {
        return jsonResp(BASE_ASSESSMENT);
      }
      if (url === "/api/v1/properties/prop-1/reservations/res-1/cancel" && init?.method === "POST") {
        submittedPayload = JSON.parse(String(init.body));
        return jsonResp({ reservationId: "res-1", status: "cancelled" });
      }
      return new Response("Not found", { status: 404 });
    });

    renderDialog({ onCompleted });

    expect(await screen.findByTestId("policy-assessment-summary")).toHaveTextContent("$150.00");
    expect(screen.getByTestId("policy-assessment-summary")).toHaveTextContent("At or past cutoff");
    expect(screen.getByTestId("policy-assessment-summary")).toHaveTextContent(/issue any refund separately/i);
    expect(screen.getByTestId("policy-rooms-released")).toHaveTextContent("Room #101");

    // Fill cancellation reason
    await user.type(screen.getByLabelText(/Cancellation reason/i), "Guest cancelled due to storm");

    // Enable permitted override -> submit button must stay disabled until override reason is entered
    await user.click(screen.getByLabelText(/Apply permitted policy override/i));
    const confirmBtn = screen.getByRole("button", { name: /Confirm Cancellation/i });
    expect(confirmBtn).toBeDisabled();

    // Entering a fee above the policy fee shows validation error
    const feeInput = screen.getByLabelText(/Override fee \(USD\)/i);
    await user.clear(feeInput);
    await user.type(feeInput, "200.00");
    expect(screen.getByText(/Cannot exceed the policy fee of \$150\.00/i)).toBeInTheDocument();

    // Click Waive fee (0) and enter required override reason
    await user.click(screen.getByRole("button", { name: /Waive fee \(0\)/i }));
    await user.type(screen.getByLabelText(/Override reason/i), "Severe weather manager waiver");
    expect(confirmBtn).toBeEnabled();

    await user.click(confirmBtn);
    await waitFor(() => {
      expect(onCompleted).toHaveBeenCalledTimes(1);
    });
    expect(submittedPayload).toEqual({
      reason: "Guest cancelled due to storm",
      expectedFeeMinor: 15000,
      override: {
        feeAmountMinor: 0,
        reason: "Severe weather manager waiver",
      },
    });
  });

  it("hides override controls and disables confirmation when blocked without override permission", async () => {
    fetchMock.mockImplementation(async (url: string) => {
      if (url === "/api/v1/properties/prop-1/reservations/res-1/policy-assessment?action=no_show") {
        return jsonResp({
          ...BASE_ASSESSMENT,
          action: "no_show",
          allowed: false,
          blockedBy: {
            code: "BUSINESS_DATE_RULE",
            detail: "no-show is only allowed after 23:00 property-local time on arrival date",
          },
          override: {
            permitted: false,
            cutoffOverridable: true,
            feeReducible: true,
          },
        });
      }
      return new Response("Not found", { status: 404 });
    });

    renderDialog({ action: "no_show" });

    expect(await screen.findByTestId("policy-assessment-blocked")).toHaveTextContent("BUSINESS_DATE_RULE");
    expect(screen.queryByTestId("policy-override-section")).not.toBeInTheDocument();
    expect(screen.getByText(/reservations\.policy_override/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Confirm No-Show/i })).toBeDisabled();
  });

  it("surfaces 409 POLICY_FEE_CHANGED with the new fee and refreshes assessment", async () => {
    const user = userEvent.setup();
    let assessmentCalls = 0;

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/reservations/res-1/policy-assessment?action=cancel") {
        assessmentCalls += 1;
        return jsonResp({
          ...BASE_ASSESSMENT,
          beforeCutoff: assessmentCalls === 1,
          fee: {
            kind: assessmentCalls === 1 ? "none" : "fixed",
            method: assessmentCalls === 1 ? "none" : "fee_charge",
            amount: { amountMinor: assessmentCalls === 1 ? 0 : 22000, currency: "USD" },
          },
        });
      }
      if (url === "/api/v1/properties/prop-1/reservations/res-1/cancel" && init?.method === "POST") {
        return jsonResp(
          {
            status: 409,
            code: "POLICY_FEE_CHANGED",
            detail: "the policy fee changed since it was shown; review the new amount and retry",
            currentFeeMinor: 22000,
          },
          409,
          "application/problem+json",
        );
      }
      return new Response("Not found", { status: 404 });
    });

    renderDialog();

    expect(await screen.findByTestId("policy-assessment-summary")).toHaveTextContent("$0.00");
    await user.type(screen.getByLabelText(/Cancellation reason/i), "Guest cancelled");
    await user.click(screen.getByRole("button", { name: /Confirm Cancellation/i }));

    const alert = await screen.findByTestId("policy-fee-changed-alert");
    expect(alert).toHaveTextContent("$220.00");

    // Refresh assessment loads updated fee
    await user.click(screen.getByRole("button", { name: /Refresh assessment/i }));
    await waitFor(() => {
      expect(screen.getByTestId("policy-assessment-summary")).toHaveTextContent("$220.00");
    });
  });

  it("keeps the policy fee intact when overriding only the no-show cutoff", async () => {
    const user = userEvent.setup();
    const onCompleted = vi.fn();
    let submittedPayload: Record<string, unknown> | null = null;

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/reservations/res-1/policy-assessment?action=no_show") {
        return jsonResp({
          ...BASE_ASSESSMENT,
          action: "no_show",
          allowed: false,
          blockedBy: {
            code: "BUSINESS_DATE_RULE",
            detail: "no-show is only allowed after 20:00 property-local time on arrival date",
          },
          fee: {
            kind: "fixed",
            method: "fee_charge",
            amount: { amountMinor: 5000, currency: "USD" },
          },
          override: {
            permitted: true,
            cutoffOverridable: true,
            feeReducible: true,
          },
        });
      }
      if (url === "/api/v1/properties/prop-1/reservations/res-1/no-show" && init?.method === "POST") {
        submittedPayload = JSON.parse(String(init.body));
        return jsonResp({ reservationId: "res-1", status: "no_show" });
      }
      return new Response("Not found", { status: 404 });
    });

    renderDialog({ action: "no_show", onCompleted });

    expect(await screen.findByTestId("policy-assessment-blocked")).toBeInTheDocument();
    await user.click(screen.getByLabelText(/Apply permitted policy override/i));
    await user.click(screen.getByLabelText(/Override no-show cutoff/i));
    await user.type(screen.getByLabelText(/Override reason/i), "Guest confirmed non-arrival by phone");
    await user.type(screen.getByLabelText(/No-show reason/i), "Early no-show release");
    await user.click(screen.getByRole("button", { name: /Confirm No-Show/i }));

    await waitFor(() => {
      expect(onCompleted).toHaveBeenCalledTimes(1);
    });
    expect(submittedPayload).toEqual({
      reason: "Early no-show release",
      expectedFeeMinor: 5000,
      override: {
        ignoreCutoff: true,
        reason: "Guest confirmed non-arrival by phone",
      },
    });
  });

  it("omits expectedFeeMinor when ignoring a late cancellation cutoff", async () => {
    const user = userEvent.setup();
    const onCompleted = vi.fn();
    let submittedPayload: Record<string, unknown> | null = null;

    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/v1/properties/prop-1/reservations/res-1/policy-assessment?action=cancel") {
        return jsonResp(BASE_ASSESSMENT);
      }
      if (url === "/api/v1/properties/prop-1/reservations/res-1/cancel" && init?.method === "POST") {
        submittedPayload = JSON.parse(String(init.body));
        return jsonResp({ reservationId: "res-1", status: "cancelled" });
      }
      return new Response("Not found", { status: 404 });
    });

    renderDialog({ action: "cancel", onCompleted });

    expect(await screen.findByTestId("policy-assessment-summary")).toHaveTextContent("$150.00");
    await user.click(screen.getByLabelText(/Apply permitted policy override/i));
    await user.click(screen.getByLabelText(/Ignore cutoff/i));
    await user.type(screen.getByLabelText(/Override reason/i), "Flight delay grace window");
    await user.type(screen.getByLabelText(/Cancellation reason/i), "Guest cancelled after cutoff");
    await user.click(screen.getByRole("button", { name: /Confirm Cancellation/i }));

    await waitFor(() => {
      expect(onCompleted).toHaveBeenCalledTimes(1);
    });
    expect(submittedPayload).toEqual({
      reason: "Guest cancelled after cutoff",
      override: {
        ignoreCutoff: true,
        reason: "Flight delay grace window",
      },
    });
  });
});
