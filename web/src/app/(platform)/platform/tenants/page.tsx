"use client";

import React, { Suspense, useState } from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { formatTimestamp } from "@/lib/format";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import { Input, SelectInput } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const DEFAULTS = { q: "", status: "", sort: "-createdAt", cursor: "" };

function PlatformTenantsContent() {
  const { values, setFilters, resetFilters } = useUrlFilters(DEFAULTS);
  const [cursorHistory, setCursorHistory] = useState<string[]>([]);

  const queryParams = {
    q: values.q || undefined,
    status: (values.status || undefined) as NonNullable<Parameters<typeof api.listPlatformTenants>[0]>["status"],
    sort: (values.sort || undefined) as NonNullable<Parameters<typeof api.listPlatformTenants>[0]>["sort"],
    cursor: values.cursor || undefined,
    limit: 20,
  };

  const tenantsQuery = useQuery({
    queryKey: queryKeys.platform.tenants(queryParams),
    queryFn: () => api.listPlatformTenants(queryParams),
  });

  const items = tenantsQuery.data?.items ?? [];
  const nextCursor = tenantsQuery.data?.nextCursor ?? null;

  return (
    <div className="space-y-5">
      <PageHeader
        title="Tenant Directory"
        description="Inspect hotel organizations registered on the platform."
      />

      <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 sm:flex-row sm:items-end">
        <div className="flex-1 space-y-1">
          <label htmlFor="tenant-search" className="text-xs font-medium text-muted-foreground">
            Search tenants
          </label>
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              id="tenant-search"
              className="pl-8"
              placeholder="Business or legal name…"
              value={values.q}
              onChange={(e) => {
                setCursorHistory([]);
                setFilters({ q: e.target.value });
              }}
            />
          </div>
        </div>
        <div className="w-full space-y-1 sm:w-44">
          <label htmlFor="tenant-status" className="text-xs font-medium text-muted-foreground">
            Status
          </label>
          <SelectInput
            id="tenant-status"
            value={values.status}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ status: e.target.value });
            }}
          >
            <option value="">All statuses</option>
            <option value="active">Active</option>
            <option value="suspended">Suspended</option>
          </SelectInput>
        </div>
        <div className="w-full space-y-1 sm:w-44">
          <label htmlFor="tenant-sort" className="text-xs font-medium text-muted-foreground">
            Sort order
          </label>
          <SelectInput
            id="tenant-sort"
            value={values.sort}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ sort: e.target.value });
            }}
          >
            {/* Values must match the API enum for ?sort (see api/openapi.yaml). */}
            <option value="-createdAt">Newest first</option>
            <option value="name">Name (A–Z)</option>
          </SelectInput>
        </div>
        {(values.q || values.status || values.cursor) && (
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

      {tenantsQuery.isLoading ? (
        <LoadingState label="Loading tenants…" />
      ) : tenantsQuery.error ? (
        <ErrorBanner
          error={tenantsQuery.error}
          onRetry={() => tenantsQuery.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          title="No tenants matched your filters"
          description="Try broadening your search criteria or clearing status filters."
        />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Tenant</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Properties</TableHead>
                <TableHead>Active Staff</TableHead>
                <TableHead>Created</TableHead>
                <TableHead className="text-right">Action</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((t) => (
                <TableRow key={t.tenantId}>
                  <TableCell>
                    <div className="font-medium">{t.name}</div>
                    {t.legalName && (
                      <div className="text-xs text-muted-foreground">
                        {t.legalName}
                      </div>
                    )}
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={t.status} />
                  </TableCell>
                  <TableCell>{t.propertyCount}</TableCell>
                  <TableCell>{t.activeStaffCount}</TableCell>
                  <TableCell className="text-muted-foreground">
                    {formatTimestamp(t.createdAt)}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button asChild variant="outline" size="sm">
                      <Link href={`/platform/tenants/${t.tenantId}`}>
                        Inspect
                      </Link>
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
            isFetching={tenantsQuery.isFetching}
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

export default function PlatformTenantsPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading tenant directory…" />}>
      <PlatformTenantsContent />
    </Suspense>
  );
}
