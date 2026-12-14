"use client";

import React, { Suspense } from "react";
import { useQuery } from "@tanstack/react-query";
import { Info } from "lucide-react";
import { api } from "@/lib/api/client";
import { hasPermission, PERMISSIONS } from "@/lib/api/permissions";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  formatBusinessDate,
  formatMoney,
  formatPercent,
  todayBusinessDate,
} from "@/lib/format";
import type {
  ReportCalculationBasis,
  ReportGranularity,
} from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
} from "@/components/shared/state-views";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { SelectInput } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

const KPI_LABEL_MAP: Record<string, string> = {
  lodgingRevenue: "Lodging Revenue",
  occupiedRoomNights: "Occupied Room Nights",
  sellableRoomNights: "Sellable Room Nights",
  occupancyRate: "Occupancy Rate",
  adr: "ADR",
  revpar: "RevPAR",
  feesTotal: "Fees",
  taxTotal: "Taxes",
  paymentsCollected: "Payments Collected",
  cashRefunds: "Cash Refunds",
  occupiedRoomRevenue: "Occupied-Night Revenue (ADR Numerator)",
  unoccupiedRoomRevenue: "Unoccupied-Night Revenue",
};

function formatDefinitionKey(key: string): string {
  return (
    KPI_LABEL_MAP[key] ??
    key
      .replace(/([A-Z])/g, " $1")
      .replace(/^./, (c) => c.toUpperCase())
      .trim()
  );
}

function formatDateBasisLabel(
  dateBasis: "posting_business_date" | "stay_night" | undefined,
): string {
  if (dateBasis === "stay_night") {
    return "Realized stay night (property-local civil night)";
  }
  return "Posting business date (property-local civil date)";
}

function HotelReportsContent() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;

  const today = todayBusinessDate();
  const defaultFrom = addBusinessDays(today, -29);
  const defaultEnd = addBusinessDays(today, 1);

  const { values, setFilters } = useUrlFilters({
    from: defaultFrom,
    end: "",
    to: "",
    granularity: "daily",
    calculation: "legacy",
  });

  // Prefer half-open `end`; gracefully map legacy `?to=` bookmarks to exclusive `end = to + 1 day`.
  const effectiveEnd =
    values.end || (values.to ? addBusinessDays(values.to, 1) : defaultEnd);

  const granularity = (
    ["daily", "weekly", "monthly"].includes(values.granularity)
      ? values.granularity
      : "daily"
  ) as ReportGranularity;

  const calculation: ReportCalculationBasis =
    values.calculation === "stay_night" ? "stay_night" : "legacy";

  const reportQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reports(tenantId, activePropertyId, {
          from: values.from,
          end: effectiveEnd,
          granularity,
          calculation,
        })
      : ["disabled"],
    queryFn: () =>
      api.getDashboardReport(activePropertyId!, {
        from: values.from,
        end: effectiveEnd,
        granularity,
        calculation,
      }),
    enabled: Boolean(activePropertyId),
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to view reports" />;
  }

  const report = reportQuery.data;
  const calc = report?.calculation;
  const isStayNight = (calc?.basis ?? calculation) === "stay_night";
  const hasFinancialAccess = hasPermission(session, PERMISSIONS.REPORTS_FINANCIAL);
  const definitionEntries = calc?.definitions
    ? Object.entries(calc.definitions)
    : [];

  return (
    <div className="space-y-6">
      <PageHeader
        title="Revenue & Occupancy Reports"
        description={`${activeProperty.name} · Currency: ${activeProperty.currency} · Time Zone: ${activeProperty.timeZone}`}
      />

      {/* Filters + Date Basis & KPI Definitions Side-by-Side */}
      <div className="grid gap-4 lg:grid-cols-12">
        <div className="space-y-4 rounded-lg border border-border bg-card p-4 lg:col-span-7">
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField
              id="rep-from"
              label="From business date (inclusive)"
              hint="Start of half-open range [from, end)"
            >
              <DateInput
                id="rep-from"
                value={values.from}
                onChange={(e) => setFilters({ from: e.target.value })}
              />
            </FormField>
            <FormField
              id="rep-end"
              label="End business date (exclusive)"
              hint={
                effectiveEnd
                  ? `Includes dates through ${formatBusinessDate(addBusinessDays(effectiveEnd, -1))}`
                  : undefined
              }
            >
              <DateInput
                id="rep-end"
                value={effectiveEnd}
                onChange={(e) => setFilters({ end: e.target.value, to: "" })}
              />
            </FormField>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField id="rep-gran" label="Granularity">
              <SelectInput
                id="rep-gran"
                value={granularity}
                onChange={(e) => setFilters({ granularity: e.target.value })}
              >
                <option value="daily">Daily</option>
                <option value="weekly">Weekly</option>
                <option value="monthly">Monthly</option>
              </SelectInput>
            </FormField>
            <FormField
              id="rep-calc"
              label="Calculation basis"
              hint="Stay-night preview attributes revenue to realized stay nights."
            >
              <SelectInput
                id="rep-calc"
                value={calculation}
                onChange={(e) => setFilters({ calculation: e.target.value })}
              >
                <option value="legacy">
                  Legacy baseline (posting business date)
                </option>
                <option value="stay_night">
                  Stay-night ADR preview (pending sign-off)
                </option>
              </SelectInput>
            </FormField>
          </div>
        </div>

        {/* Date Basis & KPI Definitions beside filters */}
        <aside
          aria-label="Report date basis and KPI definitions"
          data-testid="report-definitions-panel"
          className="space-y-3 rounded-lg border border-border bg-secondary/25 p-4 text-xs lg:col-span-5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-sm font-semibold text-foreground">
              <Info className="h-4 w-4 text-primary" aria-hidden="true" />
              <span>Date Basis &amp; KPI Definitions</span>
            </div>
            {calc && (
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant="outline" className="font-mono text-[11px]">
                  {calc.version}
                </Badge>
                <StatusBadge status={calc.status} />
              </div>
            )}
          </div>

          <dl className="space-y-1.5">
            <div>
              <dt className="font-semibold text-foreground">Date Basis</dt>
              <dd className="text-muted-foreground">
                {formatDateBasisLabel(
                  calc?.dateBasis ??
                    (calculation === "stay_night"
                      ? "stay_night"
                      : "posting_business_date"),
                )}
              </dd>
            </div>
            <div>
              <dt className="font-semibold text-foreground">Range Semantics</dt>
              <dd className="text-muted-foreground">
                Half-open{" "}
                <span className="font-mono">
                  [{calc?.range.from ?? values.from},{" "}
                  {calc?.range.endExclusive ?? effectiveEnd})
                </span>{" "}
                · inclusive dates{" "}
                {formatBusinessDate(calc?.range.from ?? values.from)} –{" "}
                {formatBusinessDate(
                  calc?.range.toInclusive ?? addBusinessDays(effectiveEnd, -1),
                )}
              </dd>
            </div>
          </dl>

          {definitionEntries.length > 0 ? (
            <div className="border-t border-border pt-2.5">
              <div className="mb-1.5 font-semibold text-foreground">
                KPI Formulas
              </div>
              <dl className="space-y-1">
                {definitionEntries.map(([key, def]) => (
                  <div key={key}>
                    <dt className="inline font-semibold text-foreground">
                      {formatDefinitionKey(key)}:{" "}
                    </dt>
                    <dd className="inline text-muted-foreground">{def}</dd>
                  </div>
                ))}
              </dl>
            </div>
          ) : (
            <p className="border-t border-border pt-2 text-muted-foreground">
              ADR divides lodging revenue by occupied room nights; RevPAR
              divides lodging revenue by sellable room nights (excluding
              out-of-service nights). Zero denominators display as &ldquo;—&rdquo;.
            </p>
          )}
        </aside>
      </div>

      {reportQuery.isLoading ? (
        <LoadingState label="Computing financial and occupancy metrics…" />
      ) : reportQuery.error ? (
        <ErrorBanner
          error={reportQuery.error}
          onRetry={() => reportQuery.refetch()}
        />
      ) : !report ? (
        <EmptyState title="No report data returned for this date range" />
      ) : (
        <>
          {!hasFinancialAccess && (
            <div
              role="note"
              data-testid="report-financial-permission-note"
              className="rounded-lg border border-border bg-secondary/40 px-4 py-3 text-xs text-muted-foreground"
            >
              <strong>Occupancy-only view:</strong> Financial figures (lodging
              revenue, ADR, RevPAR, fees, taxes, payments, and refunds) are
              hidden because your role does not include{" "}
              <span className="font-mono">reports.financial</span>.
            </div>
          )}

          {calc?.status === "preview_pending_signoff" && (
            <div
              role="note"
              className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-950"
            >
              <strong>Preview calculation ({calc.version}):</strong>{" "}
              Stay-night revenue attribution is pending finance sign-off. ADR
              uses occupied-night room revenue only so future-stay advance
              postings do not inflate ADR.
            </div>
          )}

          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Lodging Revenue (Net)</CardDescription>
                <CardTitle className="text-2xl">
                  {formatMoney(report.totals.lodgingRevenue)}
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-1 text-xs text-muted-foreground">
                <p>
                  {isStayNight
                    ? "Attributed to realized stay nights net of room credits"
                    : "Posted room charges net of discounts & room credits"}
                </p>
                {isStayNight && report.totals.occupiedRoomRevenue && (
                  <p>
                    Occupied nights: {formatMoney(report.totals.occupiedRoomRevenue)}
                    {report.totals.unoccupiedRoomRevenue
                      ? ` · Retained/unoccupied: ${formatMoney(report.totals.unoccupiedRoomRevenue)}`
                      : ""}
                  </p>
                )}
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>ADR / RevPAR</CardDescription>
                <CardTitle className="text-2xl">
                  {report.totals.adr ? formatMoney(report.totals.adr) : "—"} /{" "}
                  {report.totals.revpar
                    ? formatMoney(report.totals.revpar)
                    : "—"}
                </CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Occupancy: {formatPercent(report.totals.occupancyRate)} (
                {report.totals.occupiedRoomNights}/
                {report.totals.sellableRoomNights} sellable nights)
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Fees &amp; Taxes (Separate)</CardDescription>
                <CardTitle className="text-xl">
                  Fees: {formatMoney(report.totals.feesTotal)}
                </CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Tax: {formatMoney(report.totals.taxTotal)}
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Cash Flow (Separate)</CardDescription>
                <CardTitle className="text-xl text-emerald-700">
                  {formatMoney(report.totals.paymentsCollected)}
                </CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Cash refunds: {formatMoney(report.totals.cashRefunds)}
              </CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CardTitle>Period Breakdown ({report.granularity})</CardTitle>
                {calc && (
                  <span className="font-mono text-xs text-muted-foreground">
                    {calc.version} · {calc.dateBasis}
                  </span>
                )}
              </div>
              <CardDescription>
                Out-of-service nights ({report.totals.outOfServiceRoomNights})
                are excluded from sellable capacity. Zero denominators display as
                &ldquo;—&rdquo;.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {report.periods.length === 0 ? (
                <EmptyState title="No periods in selected range" />
              ) : (
                <div className="overflow-x-auto">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Period</TableHead>
                        <TableHead className="text-right">
                          Occ / Sellable
                        </TableHead>
                        <TableHead className="text-right">Occ %</TableHead>
                        <TableHead className="text-right">
                          Lodging Rev
                        </TableHead>
                        <TableHead className="text-right">ADR</TableHead>
                        <TableHead className="text-right">RevPAR</TableHead>
                        <TableHead className="text-right">Fees</TableHead>
                        <TableHead className="text-right">Taxes</TableHead>
                        <TableHead className="text-right">Payments</TableHead>
                        <TableHead className="text-right">Refunds</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {report.periods.map((row) => (
                        <TableRow key={row.periodStart}>
                          <TableCell className="whitespace-nowrap text-xs font-medium">
                            {formatBusinessDate(row.periodStart)}
                            {row.periodEnd !== row.periodStart &&
                              ` – ${formatBusinessDate(row.periodEnd)}`}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {row.occupiedRoomNights} / {row.sellableRoomNights}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {formatPercent(row.occupancyRate)}
                          </TableCell>
                          <TableCell className="text-right font-medium">
                            {formatMoney(row.lodgingRevenue)}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {row.adr ? formatMoney(row.adr) : "—"}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {row.revpar ? formatMoney(row.revpar) : "—"}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {formatMoney(row.feesTotal)}
                          </TableCell>
                          <TableCell className="text-right text-xs">
                            {formatMoney(row.taxTotal)}
                          </TableCell>
                          <TableCell className="text-right text-xs text-emerald-700">
                            {formatMoney(row.paymentsCollected)}
                          </TableCell>
                          <TableCell className="text-right text-xs text-rose-700">
                            {formatMoney(row.cashRefunds)}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}

export default function HotelReportsPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading reports…" />}>
      <HotelReportsContent />
    </Suspense>
  );
}

