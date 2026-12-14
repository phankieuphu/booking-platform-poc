import { formatMoney, formatTimestamp } from "@/lib/format";
import type {
  PolicyCancellationRule,
  PolicyFee,
  PolicyNoShowRule,
  PolicyTaxRule,
  TaxBreakdownLine,
} from "@/lib/api/types";

/** Formats basis points (e.g. 1250 -> "12.5%", 1000 -> "10%", 0 -> "0%"). */
export function formatBpsPercent(bps: number | null | undefined): string {
  if (bps === null || bps === undefined || !Number.isFinite(bps)) return "—";
  const pct = bps / 100;
  return `${Number.isInteger(pct) ? pct.toFixed(0) : Number(pct.toFixed(2))}%`;
}

/** Converts a user-entered percent string (e.g. "12.5") into integer basis points (1250). */
export function parsePercentToBps(input: string): number | null {
  const cleaned = input.trim();
  if (!cleaned || !/^\d+(\.\d{1,2})?$/.test(cleaned)) return null;
  const bps = Math.round(Number(cleaned) * 100);
  if (!Number.isSafeInteger(bps) || bps < 0 || bps > 10000) return null;
  return bps;
}

/** Formats integer basis points to a clean editable percentage string. */
export function formatBpsToPercentInput(bps: number): string {
  const pct = bps / 100;
  return Number.isInteger(pct) ? String(pct) : String(Number(pct.toFixed(2)));
}

/** Formats a UTC ISO instant in the property's IANA time zone with explicit time zone label. */
export function formatPropertyInstant(
  iso: string | null | undefined,
  timeZone: string,
): string {
  if (!iso) return "—";
  return `${formatTimestamp(iso, timeZone)} (${timeZone})`;
}

/** Human-readable description of a PolicyFee in the property's currency. */
export function formatPolicyFee(fee: PolicyFee, currency: string): string {
  switch (fee.kind) {
    case "none":
      return "No fee (free)";
    case "first_night":
      return "First night's room and tax per room";
    case "percent_of_room_total":
      return `${formatBpsPercent(fee.bps)} of room subtotal (excl. tax)`;
    case "fixed":
      return fee.amountMinor !== undefined
        ? `${formatMoney({ amountMinor: fee.amountMinor, currency })} fixed fee per booking`
        : "Fixed fee";
  }
}

export function formatTaxRuleSummary(tax: PolicyTaxRule): string {
  const rate = formatBpsPercent(tax.rateBps);
  const mode =
    tax.mode === "inclusive"
      ? "Tax included in quoted room prices"
      : "Tax added on top of room prices (exclusive)";
  return `${rate} · ${mode}`;
}

export function formatTaxBreakdownLabel(line: TaxBreakdownLine): string {
  if (line.unattributed) {
    return "Unattributed tax (prior or manual posting)";
  }
  const modeLabel = line.mode === "inclusive" ? "inclusive" : "exclusive";
  return `${formatBpsPercent(line.rateBps)} tax (${modeLabel})`;
}

export function formatCancellationRuleSummary(
  rule: PolicyCancellationRule,
  currency: string,
  timeZone: string,
  freeCancellationUntil?: string | null,
): string {
  if (!rule.cutoff) {
    return `${formatPolicyFee(rule.feeBeforeCutoff, currency)} at any time before arrival.`;
  }
  const cutoffDesc = freeCancellationUntil
    ? formatPropertyInstant(freeCancellationUntil, timeZone)
    : rule.cutoff.daysBeforeArrival === 0
      ? `${rule.cutoff.localTime} (${timeZone}) on arrival day`
      : `${rule.cutoff.daysBeforeArrival} day${rule.cutoff.daysBeforeArrival === 1 ? "" : "s"} before arrival at ${rule.cutoff.localTime} (${timeZone})`;

  const beforeText =
    rule.feeBeforeCutoff.kind === "none"
      ? "Free cancellation"
      : `Fee of ${formatPolicyFee(rule.feeBeforeCutoff, currency)}`;
  const afterText = formatPolicyFee(rule.feeAfterCutoff, currency);
  return `${beforeText} before ${cutoffDesc}. At or after cutoff: ${afterText}.`;
}

export function formatNoShowRuleSummary(
  rule: PolicyNoShowRule,
  currency: string,
  timeZone: string,
  noShowFrom?: string | null,
): string {
  const cutoffDesc = noShowFrom
    ? formatPropertyInstant(noShowFrom, timeZone)
    : `${rule.earliestLocalTime} (${timeZone}) on arrival day`;
  return `No-show applies from ${cutoffDesc}. Fee: ${formatPolicyFee(rule.fee, currency)}.`;
}

export function formatVersionBadge(versionNo: number | null, isLegacy: boolean): string {
  if (isLegacy) return versionNo ? `v${versionNo} (Legacy Baseline)` : "Legacy Baseline";
  return versionNo ? `v${versionNo}` : "Draft";
}
