import { describe, expect, it } from "vitest";
import {
  formatBpsPercent,
  formatBpsToPercentInput,
  formatCancellationRuleSummary,
  formatNoShowRuleSummary,
  formatPolicyFee,
  formatTaxBreakdownLabel,
  formatTaxRuleSummary,
  formatVersionBadge,
  parsePercentToBps,
} from "@/lib/policy-format";

describe("policy-format helpers", () => {
  it("converts basis points and percentage strings accurately", () => {
    expect(formatBpsPercent(0)).toBe("0%");
    expect(formatBpsPercent(1000)).toBe("10%");
    expect(formatBpsPercent(1250)).toBe("12.5%");
    expect(formatBpsPercent(875)).toBe("8.75%");
    expect(formatBpsPercent(null)).toBe("—");

    expect(parsePercentToBps("12.5")).toBe(1250);
    expect(parsePercentToBps("0")).toBe(0);
    expect(parsePercentToBps("100")).toBe(10000);
    expect(parsePercentToBps("101")).toBeNull();
    expect(parsePercentToBps("-5")).toBeNull();
    expect(parsePercentToBps("abc")).toBeNull();

    expect(formatBpsToPercentInput(1250)).toBe("12.5");
    expect(formatBpsToPercentInput(1000)).toBe("10");
  });

  it("formats policy fee kinds cleanly", () => {
    expect(formatPolicyFee({ kind: "none" }, "USD")).toBe("No fee (free)");
    expect(formatPolicyFee({ kind: "first_night" }, "USD")).toContain("First night");
    expect(
      formatPolicyFee({ kind: "percent_of_room_total", bps: 5000 }, "USD"),
    ).toBe("50% of room subtotal (excl. tax)");
    expect(
      formatPolicyFee({ kind: "fixed", amountMinor: 7500 }, "USD"),
    ).toBe("$75.00 fixed fee per booking");
  });

  it("formats tax, cancellation, no-show rules and version badges", () => {
    expect(
      formatTaxRuleSummary({
        mode: "exclusive",
        rateBps: 1000,
        rounding: "per_night_half_away_from_zero",
      }),
    ).toBe("10% · Tax added on top of room prices (exclusive)");

    expect(
      formatTaxBreakdownLabel({
        mode: "inclusive",
        rateBps: 1200,
        taxable: { amountMinor: 10000, currency: "USD" },
        tax: { amountMinor: 1200, currency: "USD" },
        unattributed: false,
      }),
    ).toBe("12% tax (inclusive)");

    expect(
      formatTaxBreakdownLabel({
        mode: null,
        rateBps: null,
        taxable: { amountMinor: 10000, currency: "USD" },
        tax: { amountMinor: 0, currency: "USD" },
        unattributed: true,
      }),
    ).toContain("Unattributed tax");

    const cancelSummary = formatCancellationRuleSummary(
      {
        cutoff: { daysBeforeArrival: 1, localTime: "18:00" },
        feeBeforeCutoff: { kind: "none" },
        feeAfterCutoff: { kind: "first_night" },
      },
      "USD",
      "America/New_York",
    );
    expect(cancelSummary).toContain("Free cancellation before 1 day before arrival at 18:00 (America/New_York)");
    expect(cancelSummary).toContain("First night's room and tax per room");

    const noShowSummary = formatNoShowRuleSummary(
      {
        earliestLocalTime: "23:00",
        fee: { kind: "first_night" },
      },
      "USD",
      "America/New_York",
    );
    expect(noShowSummary).toContain("23:00 (America/New_York)");
    expect(noShowSummary).toContain("First night");

    expect(formatVersionBadge(1, true)).toBe("v1 (Legacy Baseline)");
    expect(formatVersionBadge(3, false)).toBe("v3");
    expect(formatVersionBadge(null, false)).toBe("Draft");
  });
});
