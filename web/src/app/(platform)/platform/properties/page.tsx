"use client";

import React, { Suspense, useState } from "react";
import Link from "next/link";
import { useQuery } from "@tanstack/react-query";
import { ExternalLink, Search } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import { Input, SelectInput } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const DEFAULTS = { q: "", published: "", cursor: "" };

function PlatformPropertiesContent() {
  const { values, setFilters, resetFilters } = useUrlFilters(DEFAULTS);
  const [cursorHistory, setCursorHistory] = useState<string[]>([]);

  const queryParams = {
    q: values.q || undefined,
    published: (values.published || undefined) as NonNullable<Parameters<typeof api.listPlatformProperties>[0]>["published"],
    cursor: values.cursor || undefined,
    limit: 20,
  };

  const propertiesQuery = useQuery({
    queryKey: queryKeys.platform.properties(queryParams),
    queryFn: () => api.listPlatformProperties(queryParams),
  });

  const items = propertiesQuery.data?.items ?? [];
  const nextCursor = propertiesQuery.data?.nextCursor ?? null;

  return (
    <div className="space-y-5">
      <PageHeader
        title="Platform Properties"
        description="Cross-tenant overview of all configured hotel properties."
      />

      <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 sm:flex-row sm:items-end">
        <div className="flex-1 space-y-1">
          <label htmlFor="prop-search" className="text-xs font-medium text-muted-foreground">
            Search property or slug
          </label>
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              id="prop-search"
              className="pl-8"
              placeholder="Property name or slug…"
              value={values.q}
              onChange={(e) => {
                setCursorHistory([]);
                setFilters({ q: e.target.value });
              }}
            />
          </div>
        </div>
        <div className="w-full space-y-1 sm:w-44">
          <label htmlFor="prop-published" className="text-xs font-medium text-muted-foreground">
            Visibility
          </label>
          <SelectInput
            id="prop-published"
            value={values.published}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ published: e.target.value });
            }}
          >
            <option value="">All</option>
            <option value="true">Published</option>
            <option value="false">Draft</option>
          </SelectInput>
        </div>
        {(values.q || values.published || values.cursor) && (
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

      {propertiesQuery.isLoading ? (
        <LoadingState label="Loading platform properties…" />
      ) : propertiesQuery.error ? (
        <ErrorBanner
          error={propertiesQuery.error}
          onRetry={() => propertiesQuery.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState title="No properties found" />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Property</TableHead>
                <TableHead>Tenant</TableHead>
                <TableHead>Currency / Time Zone</TableHead>
                <TableHead>Rooms</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">Booking Page</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((p) => (
                <TableRow key={p.propertyId}>
                  <TableCell>
                    <div className="font-medium">{p.name}</div>
                    <div className="font-mono text-xs text-muted-foreground">
                      /{p.slug}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Link
                      href={`/platform/tenants/${p.tenantId}`}
                      className="text-primary hover:underline"
                    >
                      {p.tenantName ?? p.tenantId.slice(0, 8)}
                    </Link>
                  </TableCell>
                  <TableCell>
                    {p.currency} · {p.timeZone}
                  </TableCell>
                  <TableCell>{p.roomCount}</TableCell>
                  <TableCell>
                    <StatusBadge status={p.published ? "active" : "disabled"} />
                  </TableCell>
                  <TableCell className="text-right">
                    {p.published ? (
                      <Button asChild variant="outline" size="sm">
                        <Link href={`/book/${p.slug}`}>
                          Open
                          <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                        </Link>
                      </Button>
                    ) : (
                      <span className="text-xs text-muted-foreground">Unpublished</span>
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
            isFetching={propertiesQuery.isFetching}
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

export default function PlatformPropertiesPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading properties…" />}>
      <PlatformPropertiesContent />
    </Suspense>
  );
}
