"use client";

import React from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ExternalLink } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { formatTimestamp } from "@/lib/format";
import { PageHeader } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { EmptyState, ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function PlatformTenantDetailPage() {
  const params = useParams<{ tenantId: string }>();
  const tenantId = params.tenantId;

  const tenantQuery = useQuery({
    queryKey: queryKeys.platform.tenantDetail(tenantId),
    queryFn: () => api.getPlatformTenant(tenantId),
  });

  const auditQuery = useQuery({
    queryKey: queryKeys.platform.auditEvents({ tenantId, limit: 10 }),
    queryFn: () => api.listPlatformAuditEvents({ tenantId, limit: 10 }),
  });

  if (tenantQuery.isLoading) {
    return <LoadingState label="Loading tenant details…" />;
  }

  if (tenantQuery.error) {
    return (
      <ErrorBanner
        error={tenantQuery.error}
        onRetry={() => tenantQuery.refetch()}
      />
    );
  }

  const tenant = tenantQuery.data;
  if (!tenant) {
    return <EmptyState title="Tenant not found" />;
  }

  return (
    <div className="space-y-6">
      <div className="flex items-center gap-2">
        <Button asChild variant="ghost" size="sm">
          <Link href="/platform/tenants">
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            All tenants
          </Link>
        </Button>
      </div>

      <PageHeader
        title={tenant.name}
        description={tenant.legalName ?? `Tenant ID: ${tenant.tenantId}`}
        actions={<StatusBadge status={tenant.status} />}
      />

      <div className="grid gap-4 sm:grid-cols-3">
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Properties</CardDescription>
            <CardTitle className="text-2xl">{tenant.propertyCount}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Active Staff</CardDescription>
            <CardTitle className="text-2xl">{tenant.activeStaffCount}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Created</CardDescription>
            <CardTitle className="text-base">
              {formatTimestamp(tenant.createdAt)}
            </CardTitle>
          </CardHeader>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Properties</CardTitle>
          <CardDescription>
            Published and draft properties belonging to this tenant.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {tenant.properties.length === 0 ? (
            <EmptyState title="No properties configured yet" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Property</TableHead>
                  <TableHead>Slug</TableHead>
                  <TableHead>Currency / TZ</TableHead>
                  <TableHead>Rooms</TableHead>
                  <TableHead>Booking Status</TableHead>
                  <TableHead className="text-right">Public Portal</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tenant.properties.map((p) => (
                  <TableRow key={p.propertyId}>
                    <TableCell className="font-medium">{p.name}</TableCell>
                    <TableCell className="font-mono text-xs">{p.slug}</TableCell>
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
                            View
                            <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                          </Link>
                        </Button>
                      ) : (
                        <span className="text-xs text-muted-foreground">Draft</span>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex flex-row items-center justify-between">
          <div>
            <CardTitle>Recent Tenant Audit Events</CardTitle>
            <CardDescription>Latest 10 recorded events for this tenant.</CardDescription>
          </div>
          <Button asChild variant="outline" size="sm">
            <Link href={`/platform/audit?tenantId=${tenant.tenantId}`}>
              Full audit log
            </Link>
          </Button>
        </CardHeader>
        <CardContent>
          {auditQuery.isLoading ? (
            <LoadingState label="Loading recent activity…" />
          ) : auditQuery.error ? (
            <ErrorBanner error={auditQuery.error} />
          ) : (auditQuery.data?.items.length ?? 0) === 0 ? (
            <EmptyState title="No audit events recorded for this tenant" />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Time (UTC)</TableHead>
                  <TableHead>Action</TableHead>
                  <TableHead>Actor</TableHead>
                  <TableHead>Resource</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {auditQuery.data?.items.map((ev) => (
                  <TableRow key={ev.auditEventId}>
                    <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                      {formatTimestamp(ev.occurredAt, "UTC")}
                    </TableCell>
                    <TableCell className="font-mono text-xs">{ev.action}</TableCell>
                    <TableCell>{ev.actorEmail ?? "system"}</TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {ev.resourceType}
                      {ev.resourceId ? ` (${ev.resourceId.slice(0, 8)}…)` : ""}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
