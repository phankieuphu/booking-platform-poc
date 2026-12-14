import React from "react";
import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { RoomCalendarView } from "@/components/hotel/room-calendar-view";
import type { PropertyCalendarResponse } from "@/lib/api/types";

const SAMPLE_CALENDAR: PropertyCalendarResponse = {
  propertyId: "prop-1",
  from: "2026-12-14",
  to: "2026-12-16",
  currency: "USD",
  timeZone: "America/New_York",
  rooms: [
    {
      roomId: "room-101",
      roomNumber: "101",
      roomTypeId: "rt-1",
      roomTypeName: "Deluxe King",
      floorName: "Floor 1",
      operationalStatus: "cleaning",
      allocations: [
        {
          allocationId: "alloc-1",
          reservationId: "res-1",
          bookingReference: "BK-1001",
          guestName: "Linus Torvalds",
          status: "checked_in",
          startDate: "2026-12-14",
          endDate: "2026-12-16",
        },
      ],
      operationalIntervals: [
        {
          intervalId: "op-1",
          status: "maintenance",
          startDate: "2026-12-16",
          endDate: "2026-12-16",
          reason: "AC filter replacement",
        },
      ],
    },
  ],
};

describe("RoomCalendarView", () => {
  it("renders room allocations and operational intervals separately and supports list view toggle", async () => {
    const user = userEvent.setup();
    const onSelectStatus = vi.fn();

    render(
      <RoomCalendarView
        calendar={SAMPLE_CALENDAR}
        onSelectRoomStatus={onSelectStatus}
      />,
    );

    expect(screen.getAllByText(/Linus Torvalds/i).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/maintenance/i).length).toBeGreaterThan(0);

    // Toggle explicitly to list view
    const listBtn = screen.getByRole("button", { name: /^List$/i });
    await user.click(listBtn);
    expect(listBtn).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText(/AC filter replacement/i)).toBeInTheDocument();

    // Trigger status update handler
    await user.click(screen.getByRole("button", { name: /^Status$/i }));
    expect(onSelectStatus).toHaveBeenCalledWith(SAMPLE_CALENDAR.rooms[0]);
  });

  it("renders an unconfirmed hold (null reservation fields from the API) without a broken reservation link", () => {
    const calendar: PropertyCalendarResponse = {
      ...SAMPLE_CALENDAR,
      rooms: [
        {
          ...SAMPLE_CALENDAR.rooms[0],
          operationalStatus: "available",
          operationalIntervals: [],
          allocations: [
            {
              allocationId: "alloc-hold",
              reservationId: null,
              bookingReference: null,
              guestName: null,
              status: "hold",
              startDate: "2026-12-14",
              endDate: "2026-12-15",
            },
          ],
        },
      ],
    };

    const { container } = render(<RoomCalendarView calendar={calendar} />);

    expect(screen.getAllByText("Pending hold").length).toBeGreaterThan(0);
    expect(container.textContent).not.toMatch(/null/);
    for (const link of container.querySelectorAll("a")) {
      expect(link.getAttribute("href")).not.toContain("/reservations/null");
    }
  });
});
