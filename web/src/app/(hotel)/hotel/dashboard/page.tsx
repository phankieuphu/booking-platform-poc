"use client";

import React from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, CalendarDays, ClipboardList, Receipt } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  formatBusinessDate,
  formatMoney,
  formatPercent,
  todayBusinessDate,
} from "@/lib/format";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

export default function HotelDashboardPage() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const today = todayBusinessDate();
  const weekAgo = addBusinessDays(today, -6);

  const reportQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reports(tenantId, activePropertyId, {
          from: weekAgo,
          to: today,
          granularity: "daily",
        })
      : ["disabled"],
    queryFn: () =>
      api.getDashboardReport(activePropertyId!, {
        from: weekAgo,
        to: today,
        granularity: "daily",
      }),
    enabled: Boolean(activePropertyId),
  });

  const arrivalsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reservations(tenantId, activePropertyId, {
          arrivalFrom: today,
          arrivalTo: today,
          limit: 8,
        })
      : ["disabled"],
    queryFn: () =>
      api.listReservations(activePropertyId!, {
        arrivalFrom: today,
        arrivalTo: today,
        limit: 8,
      }),
    enabled: Boolean(activePropertyId),
  });

  const lowStockQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.lowStockAlerts(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listLowStockAlerts(activePropertyId!),
    enabled: Boolean(activePropertyId),
  });

  if (!activePropertyId || !activeProperty) {
    return (
      <EmptyState
        title="No property assigned"
        description="Create a property or ask your tenant owner to assign you to a property."
        action={
          <Button asChild>
            <Link href="/hotel/properties">Go to Properties &amp; Rooms</Link>
          </Button>
        }
      />
    );
  }

  const totals = reportQuery.data?.totals;
  const alerts = lowStockQuery.data?.items ?? [];
  const arrivals = arrivalsQuery.data?.items ?? [];

  return (
    <div className="space-y-6">
      <PageHeader
        title={`${activeProperty.name} — Dashboard`}
        description={`Business dates ${formatBusinessDate(weekAgo)} – ${formatBusinessDate(today)} · ${activeProperty.currency} · ${activeProperty.timeZone}`}
        actions={
          <>
            <Button asChild variant="outline" size="sm">
              <Link href="/hotel/calendar">
                <CalendarDays className="h-4 w-4" aria-hidden="true" />
                Room Calendar
              </Link>
            </Button>
            <Button asChild size="sm">
              <Link href="/hotel/reservations?new=1">
                <ClipboardList className="h-4 w-4" aria-hidden="true" />
                New Walk-In / Reservation
              </Link>
            </Button>
          </>
        }
      />

      {reportQuery.error && (
        <ErrorBanner
          error={reportQuery.error}
          onRetry={() => reportQuery.refetch()}
        />
      )}

      {reportQuery.isLoading ? (
        <LoadingState label="Loading 7-day operational KPIs…" />
      ) : (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <Card>
            <CardHeader className="pb-2">
              <CardDescription>Occupancy (7d)</CardDescription>
              <CardTitle className="text-2xl">
                {formatPercent(totals?.occupancyRate)}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              {totals?.occupiedRoomNights ?? 0} occupied /{" "}
              {totals?.sellableRoomNights ?? 0} sellable room nights
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardDescription>Lodging Revenue (7d)</CardDescription>
              <CardTitle className="text-2xl">
                {formatMoney(totals?.lodgingRevenue)}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              Net of room discounts &amp; credits
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardDescription>ADR</CardDescription>
              <CardTitle className="text-2xl">
                {totals?.adr ? formatMoney(totals.adr) : "—"}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              Lodging revenue / occupied room nights
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardDescription>RevPAR</CardDescription>
              <CardTitle className="text-2xl">
                {totals?.revpar ? formatMoney(totals.revpar) : "—"}
              </CardTitle>
            </CardHeader>
            <CardContent className="text-xs text-muted-foreground">
              Lodging revenue / sellable room nights
            </CardContent>
          </Card>
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        {/* Today's Arrivals */}
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <div>
              <CardTitle>Today&apos;s Arrivals</CardTitle>
              <CardDescription>
                Scheduled arrivals for {formatBusinessDate(today)}
              </CardDescription>
            </div>
            <Button asChild variant="outline" size="sm">
              <Link href="/hotel/reservations">All reservations</Link>
            </Button>
          </CardHeader>
          <CardContent>
            {arrivalsQuery.isLoading ? (
              <LoadingState label="Loading arrivals…" />
            ) : arrivalsQuery.error ? (
              <ErrorBanner error={arrivalsQuery.error} />
            ) : arrivals.length === 0 ? (
              <EmptyState title="No arrivals scheduled today" />
            ) : (
              <ul className="divide-y divide-border">
                {arrivals.map((res) => (
                  <li
                    key={res.reservationId}
                    className="flex items-center justify-between gap-3 py-3"
                  >
                    <div className="min-w-0">
                      <Link
                        href={`/hotel/reservations/${res.reservationId}`}
                        className="font-medium text-foreground hover:text-primary hover:underline"
                      >
                        {res.primaryGuestName}
                      </Link>
                      <div className="text-xs text-muted-foreground">
                        <span className="font-mono">{res.bookingReference}</span>
                        {" · "}
                        {res.roomCount} room{res.roomCount === 1 ? "" : "s"}
                        {res.roomNumbers.length > 0 &&
                          ` (#${res.roomNumbers.join(", #")})`}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      <StatusBadge status={res.status} />
                      <Button asChild size="sm" variant="outline">
                        <Link href={`/hotel/reservations/${res.reservationId}`}>
                          Open
                        </Link>
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>

        {/* Low Stock Alerts */}
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <div>
              <CardTitle className="flex items-center gap-2">
                <AlertTriangle
                  className="h-4 w-4 text-amber-600"
                  aria-hidden="true"
                />
                Low-Stock Alerts
              </CardTitle>
              <CardDescription>
                Committed material balances at or below reorder threshold
              </CardDescription>
            </div>
            <Button asChild variant="outline" size="sm">
              <Link href="/hotel/inventory">Manage stock</Link>
            </Button>
          </CardHeader>
          <CardContent>
            {lowStockQuery.isLoading ? (
              <LoadingState label="Checking stock levels…" />
            ) : lowStockQuery.error ? (
              <ErrorBanner error={lowStockQuery.error} />
            ) : alerts.length === 0 ? (
              <EmptyState title="All material stock levels healthy" />
            ) : (
              <ul className="divide-y divide-border">
                {alerts.map((alert) => (
                  <li
                    key={alert.alertId}
                    className="flex items-center justify-between gap-3 py-3"
                  >
                    <div>
                      <p className="font-medium text-foreground">
                        {alert.materialName}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        SKU {alert.sku}
                        {alert.locationName ? ` · ${alert.locationName}` : ""}
                      </p>
                    </div>
                    <div className="text-right">
                      <p className="text-sm font-semibold text-rose-700">
                        {alert.currentQuantity} {alert.baseUnit}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        Min {alert.reorderThreshold} {alert.baseUnit}
                      </p>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-4 pt-5">
          <div className="space-y-0.5">
            <p className="text-sm font-semibold">Quick Links</p>
            <p className="text-xs text-muted-foreground">
              Jump straight to billing folios or revenue reconciliation reports.
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button asChild variant="outline" size="sm">
              <Link href="/hotel/billing">
                <Receipt className="h-4 w-4" aria-hidden="true" />
                Folios &amp; Payments
              </Link>
            </Button>
            <Button asChild variant="outline" size="sm">
              <Link href="/hotel/reports">Revenue &amp; Occupancy Reports</Link>
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
