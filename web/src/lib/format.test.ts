import { describe, expect, it } from "vitest";
import {
  addBusinessDays,
  diffBusinessDays,
  formatBusinessDate,
  formatCountdown,
  formatMinorToMajorInput,
  formatMoney,
  formatPercent,
  parseMajorToMinor,
} from "@/lib/format";

describe("format utilities", () => {
  it("formats standard 2-decimal and zero-decimal currencies accurately", () => {
    expect(formatMoney({ amountMinor: 18550, currency: "USD" })).toBe("$185.50");
    expect(formatMoney({ amountMinor: 0, currency: "USD" })).toBe("$0.00");
    expect(formatMoney({ amountMinor: 15000, currency: "JPY" })).toBe("¥15,000");
    expect(formatMoney(null)).toBe("—");
  });

  it("parses major currency input into exact integer minor units", () => {
    expect(parseMajorToMinor("199.95", "USD")).toBe(19995);
    expect(parseMajorToMinor("1,250.00", "USD")).toBe(125000);
    expect(parseMajorToMinor("250000", "VND")).toBe(250000);
    expect(parseMajorToMinor("abc", "USD")).toBeNull();
  });

  it("formats minor units back to major form inputs for standard and zero-decimal currencies", () => {
    expect(formatMinorToMajorInput(18550, "USD")).toBe("185.50");
    expect(formatMinorToMajorInput(0, "EUR")).toBe("0.00");
    expect(formatMinorToMajorInput(15000, "JPY")).toBe("15000");
    expect(formatMinorToMajorInput(250000, "VND")).toBe("250000");
  });

  it("handles property-local business date arithmetic cleanly", () => {
    expect(addBusinessDays("2026-12-30", 3)).toBe("2027-01-02");
    expect(diffBusinessDays("2026-12-14", "2026-12-17")).toBe(3);
    expect(formatBusinessDate("2026-12-14")).toContain("2026");
  });

  it("formats hold countdowns and percentages with null/zero safety", () => {
    expect(formatCountdown(9 * 60_000 + 5_000)).toBe("09:05");
    expect(formatCountdown(0)).toBe("00:00");
    expect(formatPercent(0.754)).toBe("75.4%");
    expect(formatPercent(null)).toBe("—");
  });
});
