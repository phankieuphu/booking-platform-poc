"use client";

import React, { Suspense, useState } from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { formatMoney, formatTimestamp } from "@/lib/format";
import { useSession } from "@/lib/auth/session-context";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Input, SelectInput } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const DEFAULTS = { q: "", status: "", cursor: "" };

function HotelBillingListContent() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const { values, setFilters, resetFilters } = useUrlFilters(DEFAULTS);
  const [cursorHistory, setCursorHistory] = useState<string[]>([]);

  const queryParams = {
    q: values.q || undefined,
    status: (values.status || undefined) as NonNullable<Parameters<typeof api.listFolios>[1]>["status"],
    cursor: values.cursor || undefined,
    limit: 20,
  };

  const foliosQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.folios(tenantId, activePropertyId, queryParams)
      : ["disabled"],
    queryFn: () => api.listFolios(activePropertyId!, queryParams),
    enabled: Boolean(activePropertyId),
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to manage folios and billing" />;
  }

  const items = foliosQuery.data?.items ?? [];
  const nextCursor = foliosQuery.data?.nextCursor ?? null;

  return (
    <div className="space-y-5">
      <PageHeader
        title="Folios & Billing"
        description={`Guest folios, immutable financial entries, sequential invoices, payments, and refunds for ${activeProperty.name}.`}
      />

      <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 sm:flex-row sm:items-end">
        <div className="flex-1 space-y-1">
          <label htmlFor="folio-search" className="text-xs font-medium text-muted-foreground">
            Search guest or booking reference
          </label>
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              id="folio-search"
              className="pl-8"
              placeholder="Booking ref or guest name…"
              value={values.q}
              onChange={(e) => {
                setCursorHistory([]);
                setFilters({ q: e.target.value });
              }}
            />
          </div>
        </div>
        <div className="w-full space-y-1 sm:w-44">
          <label htmlFor="folio-status" className="text-xs font-medium text-muted-foreground">
            Folio status
          </label>
          <SelectInput
            id="folio-status"
            value={values.status}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ status: e.target.value });
            }}
          >
            <option value="">All</option>
            <option value="open">Open</option>
            <option value="settled">Settled</option>
            <option value="closed">Closed</option>
          </SelectInput>
        </div>
        {(values.q || values.status) && (
          <Button
            variant="ghost"
            onClick={() => {
              setCursorHistory([]);
              resetFilters();
            }}
          >
            Reset
          </Button>
        )}
      </div>

      {foliosQuery.isLoading ? (
        <LoadingState label="Loading folios…" />
      ) : foliosQuery.error ? (
        <ErrorBanner
          error={foliosQuery.error}
          onRetry={() => foliosQuery.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          title="No folios found"
          description="Folios are created automatically for confirmed reservations and walk-ins."
        />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Guest / Booking Ref</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">Charges</TableHead>
                <TableHead className="text-right">Paid</TableHead>
                <TableHead className="text-right">Refunded</TableHead>
                <TableHead className="text-right">Balance Due</TableHead>
                <TableHead>Updated</TableHead>
                <TableHead className="text-right">Action</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((f) => (
                <TableRow key={f.folioId}>
                  <TableCell>
                    <div className="font-medium">{f.guestName}</div>
                    {f.bookingReference && (
                      <div className="font-mono text-xs text-muted-foreground">
                        {f.bookingReference}
                      </div>
                    )}
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={f.status} />
                  </TableCell>
                  <TableCell className="text-right">
                    {formatMoney(f.chargesTotal)}
                  </TableCell>
                  <TableCell className="text-right text-emerald-700">
                    {formatMoney(f.paymentsTotal)}
                  </TableCell>
                  <TableCell className="text-right text-muted-foreground">
                    {formatMoney(f.refundsTotal)}
                  </TableCell>
                  <TableCell className="text-right font-semibold">
                    {formatMoney(f.balanceDue)}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {formatTimestamp(f.updatedAt)}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button asChild variant="outline" size="sm">
                      <Link href={`/hotel/billing/${f.folioId}`}>Open Folio</Link>
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          <CursorPaginationBar
            itemCount={items.length}
            hasPrevious={cursorHistory.length > 0}
            hasNext={Boolean(nextCursor)}
            isFetching={foliosQuery.isFetching}
            onPrevious={() => {
              const prev = [...cursorHistory];
              const target = prev.pop() ?? "";
              setCursorHistory(prev);
              setFilters({ cursor: target }, { resetCursor: false });
            }}
            onNext={() => {
              if (!nextCursor) return;
              setCursorHistory((h) => [...h, values.cursor]);
              setFilters({ cursor: nextCursor }, { resetCursor: false });
            }}
          />
        </>
      )}
    </div>
  );
}

export default function HotelBillingPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading billing…" />}>
      <HotelBillingListContent />
    </Suspense>
  );
}
