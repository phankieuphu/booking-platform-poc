"use client";

import React, { Suspense } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  formatBusinessDate,
  formatMoney,
  formatPercent,
  todayBusinessDate,
} from "@/lib/format";
import type { ReportGranularity } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { SelectInput } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

function HotelReportsContent() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;

  const today = todayBusinessDate();
  const defaultFrom = addBusinessDays(today, -29);
  const { values, setFilters } = useUrlFilters({
    from: defaultFrom,
    to: today,
    granularity: "daily",
  });

  const granularity = (
    ["daily", "weekly", "monthly"].includes(values.granularity)
      ? values.granularity
      : "daily"
  ) as ReportGranularity;

  const reportQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reports(tenantId, activePropertyId, {
          from: values.from,
          to: values.to,
          granularity,
        })
      : ["disabled"],
    queryFn: () =>
      api.getDashboardReport(activePropertyId!, {
        from: values.from,
        to: values.to,
        granularity,
      }),
    enabled: Boolean(activePropertyId),
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to view reports" />;
  }

  const report = reportQuery.data;

  return (
    <div className="space-y-6">
      <PageHeader
        title="Revenue & Occupancy Reports"
        description={`${activeProperty.name} · Currency: ${activeProperty.currency} · Time Zone: ${activeProperty.timeZone}`}
      />

      <div className="grid gap-4 rounded-lg border border-border bg-card p-4 sm:grid-cols-3">
        <FormField id="rep-from" label="Business date from">
          <DateInput
            id="rep-from"
            value={values.from}
            onChange={(e) => setFilters({ from: e.target.value })}
          />
        </FormField>
        <FormField id="rep-to" label="Business date to">
          <DateInput
            id="rep-to"
            value={values.to}
            onChange={(e) => setFilters({ to: e.target.value })}
          />
        </FormField>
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
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Lodging Revenue (Net)</CardDescription>
                <CardTitle className="text-2xl">
                  {formatMoney(report.totals.lodgingRevenue)}
                </CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Posted room charges net of discounts &amp; room credits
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
              <CardTitle>Period Breakdown ({report.granularity})</CardTitle>
              <CardDescription>
                Out-of-service nights ({report.totals.outOfServiceRoomNights}) are excluded from sellable capacity. Zero denominators display as &ldquo;—&rdquo;.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {report.periods.length === 0 ? (
                <EmptyState title="No periods in selected range" />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Period</TableHead>
                      <TableHead className="text-right">Occ / Sellable</TableHead>
                      <TableHead className="text-right">Occ %</TableHead>
                      <TableHead className="text-right">Lodging Rev</TableHead>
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
