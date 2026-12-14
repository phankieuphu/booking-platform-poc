"use client";

import React from "react";
import { FileCheck2, Info } from "lucide-react";
import { formatMoney } from "@/lib/format";
import {
  formatCancellationRuleSummary,
  formatNoShowRuleSummary,
  formatTaxBreakdownLabel,
  formatTaxRuleSummary,
  formatVersionBadge,
} from "@/lib/policy-format";
import type { AgreedTerms, TaxBreakdownLine } from "@/lib/api/types";
import { Badge } from "@/components/ui/badge";

export function TaxBreakdownList({
  lines,
  className,
}: {
  lines: TaxBreakdownLine[] | null | undefined;
  className?: string;
}) {
  if (!lines || lines.length === 0) return null;

  return (
    <div
      className={className ?? "space-y-1.5 rounded-md border border-border bg-secondary/20 p-2.5 text-xs"}
      data-testid="tax-breakdown"
    >
      <div className="font-semibold text-foreground">Tax Breakdown</div>
      <ul className="space-y-1">
        {lines.map((line, idx) => (
          <li
            key={`${line.mode ?? "unattributed"}-${line.rateBps ?? idx}-${idx}`}
            className="flex flex-wrap items-baseline justify-between gap-2 text-muted-foreground"
          >
            <span>
              {formatTaxBreakdownLabel(line)}{" "}
              <span className="text-[11px]">
                (taxable {formatMoney(line.taxable)})
              </span>
            </span>
            <span className="font-medium text-foreground">
              {formatMoney(line.tax)}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function AgreedTermsSummary({
  terms,
  currency,
  heading = "Agreed Booking Terms",
  compact = false,
}: {
  terms: AgreedTerms | null | undefined;
  currency: string;
  heading?: string;
  compact?: boolean;
}) {
  if (!terms) return null;

  return (
    <section
      aria-label={heading}
      data-testid="agreed-terms-summary"
      className="space-y-3 rounded-lg border border-border bg-secondary/25 p-4 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-sm font-semibold text-foreground">
          <FileCheck2 className="h-4 w-4 text-primary" aria-hidden="true" />
          <span>{heading}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge variant="outline" className="font-mono text-[11px]">
            {formatVersionBadge(terms.versionNo, terms.legacy)}
          </Badge>
          <Badge variant="secondary" className="text-[11px]">
            {terms.timeZone}
          </Badge>
        </div>
      </div>

      <dl className={compact ? "space-y-2" : "grid gap-3 sm:grid-cols-3"}>
        <div>
          <dt className="font-semibold text-foreground">Cancellation</dt>
          <dd className="mt-0.5 text-muted-foreground">
            {formatCancellationRuleSummary(
              terms.cancellation,
              currency,
              terms.timeZone,
              terms.freeCancellationUntil,
            )}
          </dd>
        </div>
        <div>
          <dt className="font-semibold text-foreground">No-Show</dt>
          <dd className="mt-0.5 text-muted-foreground">
            {formatNoShowRuleSummary(
              terms.noShow,
              currency,
              terms.timeZone,
              terms.noShowFrom,
            )}
          </dd>
        </div>
        <div>
          <dt className="font-semibold text-foreground">Tax Basis</dt>
          <dd className="mt-0.5 text-muted-foreground">
            {formatTaxRuleSummary(terms.tax)}
          </dd>
        </div>
      </dl>

      {terms.backfilled && (
        <p className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
          <Info className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          Terms reconstructed from the property&apos;s legacy baseline in force when this booking was created.
        </p>
      )}
    </section>
  );
}
