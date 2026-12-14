"use client";

import React, { Suspense, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { formatTimestamp } from "@/lib/format";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader } from "@/components/shared/page-header";
import { DateInput } from "@/components/shared/page-header";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const DEFAULTS = {
  tenantId: "",
  action: "",
  actor: "",
  from: "",
  to: "",
  cursor: "",
};

function PlatformAuditContent() {
  const { values, setFilters, resetFilters } = useUrlFilters(DEFAULTS);
  const [cursorHistory, setCursorHistory] = useState<string[]>([]);

  const queryParams = {
    tenantId: values.tenantId || undefined,
    action: values.action || undefined,
    actor: values.actor || undefined,
    from: values.from || undefined,
    to: values.to || undefined,
    cursor: values.cursor || undefined,
    limit: 25,
  };

  const auditQuery = useQuery({
    queryKey: queryKeys.platform.auditEvents(queryParams),
    queryFn: () => api.listPlatformAuditEvents(queryParams),
  });

  const items = auditQuery.data?.items ?? [];
  const nextCursor = auditQuery.data?.nextCursor ?? null;

  return (
    <div className="space-y-5">
      <PageHeader
        title="System Activity & Audit History"
        description="Immutable security, access, reservation, stock, and billing audit trail."
      />

      <div className="grid gap-3 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-6">
        <div className="space-y-1">
          <label htmlFor="audit-action" className="text-xs font-medium text-muted-foreground">
            Action
          </label>
          <Input
            id="audit-action"
            placeholder="e.g. reservation.transfer"
            value={values.action}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ action: e.target.value });
            }}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="audit-actor" className="text-xs font-medium text-muted-foreground">
            Actor email
          </label>
          <Input
            id="audit-actor"
            placeholder="staff@hotel.example"
            value={values.actor}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ actor: e.target.value });
            }}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="audit-tenant" className="text-xs font-medium text-muted-foreground">
            Tenant ID
          </label>
          <Input
            id="audit-tenant"
            placeholder="UUIDv7…"
            value={values.tenantId}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ tenantId: e.target.value });
            }}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="audit-from" className="text-xs font-medium text-muted-foreground">
            From date
          </label>
          <DateInput
            id="audit-from"
            value={values.from}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ from: e.target.value });
            }}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="audit-to" className="text-xs font-medium text-muted-foreground">
            To date
          </label>
          <DateInput
            id="audit-to"
            value={values.to}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ to: e.target.value });
            }}
          />
        </div>
        <div className="flex items-end">
          <Button
            variant="outline"
            className="w-full"
            onClick={() => {
              setCursorHistory([]);
              resetFilters();
            }}
          >
            Clear filters
          </Button>
        </div>
      </div>

      {auditQuery.isLoading ? (
        <LoadingState label="Loading audit events…" />
      ) : auditQuery.error ? (
        <ErrorBanner error={auditQuery.error} onRetry={() => auditQuery.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState
          title="No audit events match"
          description="Adjust your date range or action filters to view recorded activity."
        />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Timestamp (UTC)</TableHead>
                <TableHead>Action</TableHead>
                <TableHead>Actor</TableHead>
                <TableHead>Resource</TableHead>
                <TableHead>Reason / Request ID</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((ev) => (
                <TableRow key={ev.auditEventId}>
                  <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                    {formatTimestamp(ev.occurredAt, "UTC")}
                  </TableCell>
                  <TableCell className="font-mono text-xs font-medium">
                    {ev.action}
                  </TableCell>
                  <TableCell className="text-xs">
                    {ev.actorEmail ?? "system"}
                  </TableCell>
                  <TableCell className="text-xs">
                    <span className="font-medium">{ev.resourceType}</span>
                    {ev.resourceId && (
                      <div className="font-mono text-[11px] text-muted-foreground">
                        {ev.resourceId}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {ev.reason && <div className="text-foreground">{ev.reason}</div>}
                    {ev.requestId && (
                      <div className="font-mono text-[11px]">
                        req: {ev.requestId}
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>

          <CursorPaginationBar
            itemCount={items.length}
            hasPrevious={cursorHistory.length > 0}
            hasNext={Boolean(nextCursor)}
            isFetching={auditQuery.isFetching}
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

export default function PlatformAuditPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading audit log…" />}>
      <PlatformAuditContent />
    </Suspense>
  );
}
