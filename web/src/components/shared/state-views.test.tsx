import React from "react";
import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiError } from "@/lib/api/problem";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
} from "@/components/shared/state-views";
import { StatusBadge } from "@/components/shared/status-badge";

describe("Shared UI state views", () => {
  it("renders ApiError with code, requestId, and refresh-state CTA on 409 conflicts", async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const conflict = new ApiError({
      status: 409,
      code: "INVENTORY_CONFLICT",
      detail: "Room 101 is no longer available for these dates.",
      requestId: "req-9988",
    });

    render(<ErrorBanner error={conflict} onRetry={onRetry} />);

    expect(screen.getByRole("alert")).toHaveTextContent(
      "State changed on server — refresh required",
    );
    expect(screen.getByText(/INVENTORY_CONFLICT/)).toBeInTheDocument();
    expect(screen.getByText(/req-9988/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Refresh data/i }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("renders accessible LoadingState, EmptyState, and StatusBadge", () => {
    render(
      <div>
        <LoadingState label="Fetching folios…" />
        <EmptyState title="No folios yet" description="Create a booking first." />
        <StatusBadge status="checked_in" />
      </div>,
    );

    expect(screen.getByRole("status")).toHaveTextContent("Fetching folios…");
    expect(screen.getByText("No folios yet")).toBeInTheDocument();
    expect(screen.getByText("Checked In")).toBeInTheDocument();
  });
});
