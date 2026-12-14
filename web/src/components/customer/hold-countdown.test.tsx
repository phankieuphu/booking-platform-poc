import React from "react";
import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HoldCountdown } from "@/components/customer/hold-countdown";

describe("HoldCountdown", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-14T10:00:00Z"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("counts down and invokes onExpire exactly once upon expiry", () => {
    const onExpire = vi.fn();
    render(
      <HoldCountdown
        expiresAt="2026-12-14T10:00:02Z"
        onExpire={onExpire}
      />,
    );

    expect(screen.getByText("00:02")).toBeInTheDocument();
    expect(onExpire).not.toHaveBeenCalled();

    act(() => {
      vi.advanceTimersByTime(2000);
    });

    expect(
      screen.getByText(/Your room hold has expired/i),
    ).toBeInTheDocument();
    expect(onExpire).toHaveBeenCalledTimes(1);

    // Advancing further must not re-fire onExpire
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(onExpire).toHaveBeenCalledTimes(1);
  });
});
