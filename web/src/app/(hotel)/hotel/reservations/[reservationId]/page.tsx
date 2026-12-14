"use client";

import React, { useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowRightLeft,
  Ban,
  LogIn,
  LogOut,
  Receipt,
  UserX,
} from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { formatBusinessDate, formatMoney, formatTimestamp } from "@/lib/format";
import { useSession } from "@/lib/auth/session-context";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import { ConfirmDialog } from "@/components/shared/confirm-dialog";
import {
  AgreedTermsSummary,
  TaxBreakdownList,
} from "@/components/customer/policy-terms-card";
import { PolicyCommandDialog } from "@/components/hotel/policy-command-dialog";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
  SuccessBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export default function HotelReservationDetailPage() {
  const params = useParams<{ reservationId: string }>();
  const reservationId = params.reservationId;
  const { session, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const [notice, setNotice] = useState<string | null>(null);
  const [confirmAction, setConfirmAction] = useState<
    "check_in" | "check_out" | null
  >(null);
  const [policyAction, setPolicyAction] = useState<"cancel" | "no_show" | null>(
    null,
  );
  const [actionReason, setActionReason] = useState("");

  // Transfer dialog state
  const [transferOpen, setTransferOpen] = useState(false);
  const [fromRoomId, setFromRoomId] = useState("");
  const [toRoomId, setToRoomId] = useState("");
  const [transferDate, setTransferDate] = useState("");
  const [transferReprice, setTransferReprice] = useState(false);
  const [transferReason, setTransferReason] = useState("");

  // Edit stay dates dialog
  const [editOpen, setEditOpen] = useState(false);
  const [editArrival, setEditArrival] = useState("");
  const [editDeparture, setEditDeparture] = useState("");
  const [editReprice, setEditReprice] = useState(true);
  const [editApplyCurrentPolicy, setEditApplyCurrentPolicy] = useState(false);
  const [editReason, setEditReason] = useState("");

  const detailQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reservationDetail(
          tenantId,
          activePropertyId,
          reservationId,
        )
      : ["disabled"],
    queryFn: () => api.getReservation(activePropertyId!, reservationId),
    enabled: Boolean(activePropertyId),
  });

  const roomsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.rooms(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRooms(activePropertyId!),
    enabled: Boolean(activePropertyId) && transferOpen,
  });

  const invalidateProperty = () => {
    if (activePropertyId) {
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.all(tenantId, activePropertyId),
      });
    }
  };

  const commandMutation = useMutation({
    mutationFn: async (action: "check_in" | "check_out") => {
      const reason = actionReason.trim();
      if (action === "check_in") {
        return api.checkInReservation(activePropertyId!, reservationId, {
          reason: reason || undefined,
        });
      }
      return api.checkOutReservation(activePropertyId!, reservationId, {
        reason: reason || undefined,
      });
    },
    onSuccess: (updated, action) => {
      queryClient.setQueryData(
        queryKeys.property.reservationDetail(
          tenantId,
          activePropertyId!,
          reservationId,
        ),
        updated,
      );
      invalidateProperty();
      setConfirmAction(null);
      setActionReason("");
      setNotice(`Reservation ${action.replace("_", " ")} completed.`);
    },
  });

  const transferMutation = useMutation({
    mutationFn: () =>
      api.transferReservation(activePropertyId!, reservationId, {
        fromRoomId,
        toRoomId,
        effectiveDate: transferDate || undefined,
        reprice: transferReprice,
        reason: transferReason.trim() || "Front-desk room transfer",
      }),
    onSuccess: (updated) => {
      queryClient.setQueryData(
        queryKeys.property.reservationDetail(
          tenantId,
          activePropertyId!,
          reservationId,
        ),
        updated,
      );
      invalidateProperty();
      setTransferOpen(false);
      setNotice("Room transfer applied atomically and calendar updated.");
    },
  });

  const editMutation = useMutation({
    mutationFn: () =>
      api.updateReservation(activePropertyId!, reservationId, {
        arrival: editArrival,
        departure: editDeparture,
        reprice: editReprice,
        ...(editApplyCurrentPolicy ? { applyCurrentPolicy: true } : {}),
        reason: editReason.trim() || undefined,
      }),
    onSuccess: (updated) => {
      queryClient.setQueryData(
        queryKeys.property.reservationDetail(
          tenantId,
          activePropertyId!,
          reservationId,
        ),
        updated,
      );
      invalidateProperty();
      setEditOpen(false);
      setNotice(
        editApplyCurrentPolicy
          ? "Reservation updated and re-pinned to the property's current operating policy."
          : "Reservation dates updated.",
      );
    },
  });

  if (!activePropertyId) {
    return <EmptyState title="Select a property first" />;
  }

  if (detailQuery.isLoading) {
    return <LoadingState label="Loading reservation details…" />;
  }

  if (detailQuery.error) {
    return (
      <ErrorBanner
        error={detailQuery.error}
        onRetry={() => detailQuery.refetch()}
      />
    );
  }

  const res = detailQuery.data;
  if (!res) {
    return <EmptyState title="Reservation not found" />;
  }

  const canCheckIn = res.status === "confirmed";
  const canCheckOut = res.status === "checked_in";
  const canTransfer = res.status === "confirmed" || res.status === "checked_in";
  const canCancel = res.status === "confirmed" || res.status === "hold";
  const canNoShow = res.status === "confirmed";

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-2">
        <Button asChild variant="ghost" size="sm">
          <Link href="/hotel/reservations">
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            All reservations
          </Link>
        </Button>
        {res.folioId && (
          <Button asChild variant="outline" size="sm">
            <Link href={`/hotel/billing/${res.folioId}`}>
              <Receipt className="h-4 w-4" aria-hidden="true" />
              Open Folio &amp; Billing
            </Link>
          </Button>
        )}
      </div>

      <PageHeader
        title={`Reservation ${res.bookingReference}`}
        description={`${res.primaryGuestName} · ${formatBusinessDate(res.arrival)} → ${formatBusinessDate(res.departure)}`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <StatusBadge status={res.status} />
            <StatusBadge status={res.paymentStatus} />
          </div>
        }
      />

      {notice && <SuccessBanner message={notice} />}
      {commandMutation.isPending && (
        <PendingMutationBanner label="Applying front-desk stay transition…" />
      )}
      {commandMutation.error && (
        <ErrorBanner
          error={commandMutation.error}
          onRetry={() => detailQuery.refetch()}
        />
      )}

      {/* Front-desk command bar */}
      <Card>
        <CardHeader className="pb-3">
          <CardTitle>Front-Desk Stay Actions</CardTitle>
          <CardDescription>
            Transitions validate local business dates, room availability, and record audit history.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Button
            disabled={!canCheckIn}
            onClick={() => {
              commandMutation.reset();
              setConfirmAction("check_in");
            }}
          >
            <LogIn className="h-4 w-4" aria-hidden="true" />
            Check In
          </Button>
          <Button
            variant="outline"
            disabled={!canTransfer}
            onClick={() => {
              transferMutation.reset();
              setFromRoomId(res.assignments[0]?.roomId ?? "");
              setToRoomId("");
              setTransferDate("");
              setTransferReprice(false);
              setTransferReason("");
              setTransferOpen(true);
            }}
          >
            <ArrowRightLeft className="h-4 w-4" aria-hidden="true" />
            Transfer Room
          </Button>
          <Button
            variant="outline"
            disabled={!canCheckOut}
            onClick={() => {
              commandMutation.reset();
              setConfirmAction("check_out");
            }}
          >
            <LogOut className="h-4 w-4" aria-hidden="true" />
            Check Out
          </Button>
          <Button
            variant="outline"
            disabled={!canTransfer}
            onClick={() => {
              editMutation.reset();
              setEditArrival(res.arrival);
              setEditDeparture(res.departure);
              setEditReprice(true);
              setEditApplyCurrentPolicy(false);
              setEditReason("");
              setEditOpen(true);
            }}
          >
            Modify Dates
          </Button>
          <Button
            variant="outline"
            disabled={!canNoShow}
            onClick={() => {
              commandMutation.reset();
              setPolicyAction("no_show");
            }}
          >
            <UserX className="h-4 w-4" aria-hidden="true" />
            Mark No-Show
          </Button>
          <Button
            variant="destructive"
            disabled={!canCancel}
            onClick={() => {
              commandMutation.reset();
              setPolicyAction("cancel");
            }}
          >
            <Ban className="h-4 w-4" aria-hidden="true" />
            Cancel Stay
          </Button>
        </CardContent>
      </Card>

      {/* Summary Cards */}
      <div className="grid gap-4 md:grid-cols-3">
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Confirmed Price Snapshot</CardDescription>
            <CardTitle className="text-2xl">
              {formatMoney(res.confirmedTotal)}
            </CardTitle>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {res.originalTotal &&
            res.originalTotal.amountMinor !== res.confirmedTotal.amountMinor ? (
              <span>
                Original snapshot: {formatMoney(res.originalTotal)} (repriced on
                stay modification)
              </span>
            ) : (
              <span>Rate locked at confirmation</span>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Party &amp; Source</CardDescription>
            <CardTitle className="text-base">
              {res.adults} adult{res.adults === 1 ? "" : "s"}
              {res.children > 0 ? `, ${res.children} child(ren)` : ""}
            </CardTitle>
          </CardHeader>
          <CardContent className="text-xs capitalize text-muted-foreground">
            Source: {res.source.replace(/_/g, " ")}
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Special Requests</CardDescription>
            <CardTitle className="text-sm font-normal">
              {res.specialRequests || "None recorded"}
            </CardTitle>
          </CardHeader>
        </Card>
      </div>

      {/* Pinned Operating Policy Terms & Tax Breakdown */}
      {(res.agreedTerms || (res.taxBreakdown && res.taxBreakdown.length > 0)) && (
        <div className="space-y-3">
          <AgreedTermsSummary
            terms={res.agreedTerms}
            currency={res.confirmedTotal.currency}
            heading="Pinned Operating Policy Terms"
          />
          <TaxBreakdownList lines={res.taxBreakdown} />
        </div>
      )}

      {/* Physical Room Allocations */}
      <Card>
        <CardHeader>
          <CardTitle>Room Allocations</CardTitle>
          <CardDescription>
            Half-open stay intervals per assigned physical room. Transfers split into sequential segments.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Room</TableHead>
                <TableHead>Room Type</TableHead>
                <TableHead>Interval</TableHead>
                <TableHead className="text-right">Snapshot Subtotal</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {res.assignments.map((a) => (
                <TableRow key={a.allocationId}>
                  <TableCell className="font-semibold">#{a.roomNumber}</TableCell>
                  <TableCell>{a.roomTypeName}</TableCell>
                  <TableCell>
                    {formatBusinessDate(a.startDate)} →{" "}
                    {formatBusinessDate(a.endDate)}
                  </TableCell>
                  <TableCell className="text-right font-medium">
                    {formatMoney(a.nightlySnapshotTotal)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {/* Audit History */}
      <Card>
        <CardHeader>
          <CardTitle>Reservation Audit History</CardTitle>
        </CardHeader>
        <CardContent>
          {res.history.length === 0 ? (
            <EmptyState title="No state transitions recorded yet" />
          ) : (
            <ul className="divide-y divide-border text-sm">
              {res.history.map((h) => (
                <li
                  key={h.eventId}
                  className="flex flex-wrap items-center justify-between gap-2 py-2.5"
                >
                  <div>
                    <span className="font-mono text-xs font-semibold">
                      {h.action}
                    </span>
                    {h.reason && (
                      <span className="ml-2 text-muted-foreground">
                        — {h.reason}
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-muted-foreground">
                    {h.actorEmail ?? "system"} · {formatTimestamp(h.occurredAt)}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      {/* Confirm Check-In / Check-Out Dialog */}
      <ConfirmDialog
        open={Boolean(confirmAction)}
        onOpenChange={(open) => !open && setConfirmAction(null)}
        title={
          confirmAction === "check_in"
            ? "Check in guest?"
            : "Check out guest?"
        }
        description={
          confirmAction === "check_out"
            ? "Check-out ends occupancy and sets the physical room to cleaning."
            : "Check-in begins active occupancy on the assigned physical room(s)."
        }
        confirmLabel={
          confirmAction === "check_in"
            ? "Confirm Check-In"
            : "Confirm Check-Out"
        }
        isPending={commandMutation.isPending}
        onConfirm={() => {
          if (confirmAction) commandMutation.mutate(confirmAction);
        }}
      >
        <FormField id="cmd-reason" label="Audit reason">
          <Input
            id="cmd-reason"
            value={actionReason}
            onChange={(e) => setActionReason(e.target.value)}
            placeholder="Optional check-in / check-out note"
          />
        </FormField>
      </ConfirmDialog>

      {/* Policy-Aware Cancel / No-Show Dialog */}
      <PolicyCommandDialog
        open={Boolean(policyAction)}
        onOpenChange={(open) => !open && setPolicyAction(null)}
        action={policyAction}
        propertyId={activePropertyId}
        reservationId={reservationId}
        bookingReference={res.bookingReference}
        onCompleted={(updated, action) => {
          queryClient.setQueryData(
            queryKeys.property.reservationDetail(
              tenantId,
              activePropertyId,
              reservationId,
            ),
            updated,
          );
          invalidateProperty();
          setNotice(
            action === "cancel"
              ? "Reservation cancelled under pinned policy and rooms released."
              : "Reservation marked no-show under pinned policy and rooms released.",
          );
        }}
        onStateConflictRefresh={() => detailQuery.refetch()}
      />

      {/* Transfer Room Dialog */}
      <Dialog open={transferOpen} onOpenChange={setTransferOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Transfer Physical Room</DialogTitle>
            <DialogDescription>
              Ends the old room allocation segment and allocates the replacement room in one atomic transaction.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              transferMutation.mutate();
            }}
          >
            {transferMutation.error && (
              <ErrorBanner error={transferMutation.error} />
            )}
            <FormField id="tr-from" label="Current room" required>
              <SelectInput
                id="tr-from"
                required
                value={fromRoomId}
                onChange={(e) => setFromRoomId(e.target.value)}
              >
                {res.assignments.map((a) => (
                  <option key={a.allocationId} value={a.roomId}>
                    Room #{a.roomNumber} ({a.roomTypeName})
                  </option>
                ))}
              </SelectInput>
            </FormField>
            <FormField id="tr-to" label="Replacement room" required>
              <SelectInput
                id="tr-to"
                required
                value={toRoomId}
                onChange={(e) => setToRoomId(e.target.value)}
              >
                <option value="">Select available room…</option>
                {(roomsQuery.data?.items ?? [])
                  .filter((r) => r.roomId !== fromRoomId)
                  .map((r) => (
                    <option key={r.roomId} value={r.roomId}>
                      Room #{r.roomNumber} ({r.roomTypeName ?? r.operationalStatus})
                    </option>
                  ))}
              </SelectInput>
            </FormField>
            <FormField
              id="tr-date"
              label="Effective date (optional)"
              hint="Defaults to current property business date."
            >
              <DateInput
                id="tr-date"
                value={transferDate}
                onChange={(e) => setTransferDate(e.target.value)}
              />
            </FormField>
            <FormField id="tr-reason" label="Reason for transfer" required>
              <Input
                id="tr-reason"
                required
                value={transferReason}
                onChange={(e) => setTransferReason(e.target.value)}
                placeholder="Guest upgrade / maintenance issue"
              />
            </FormField>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={transferReprice}
                onChange={(e) => setTransferReprice(e.target.checked)}
                className="h-4 w-4 accent-primary"
              />
              Reprice remaining nights to new room type rate
            </label>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setTransferOpen(false)}
                disabled={transferMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={transferMutation.isPending}>
                {transferMutation.isPending ? "Transferring…" : "Confirm transfer"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Modify Stay Dates Dialog */}
      <Dialog open={editOpen} onOpenChange={setEditOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Modify Stay Dates</DialogTitle>
            <DialogDescription>
              Full change rolls back if replacement inventory is unavailable.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              editMutation.mutate();
            }}
          >
            {editMutation.error && <ErrorBanner error={editMutation.error} />}
            <div className="grid gap-3 sm:grid-cols-2">
              <FormField id="ed-arr" label="Arrival" required>
                <DateInput
                  id="ed-arr"
                  required
                  value={editArrival}
                  onChange={(e) => setEditArrival(e.target.value)}
                />
              </FormField>
              <FormField id="ed-dep" label="Departure" required>
                <DateInput
                  id="ed-dep"
                  required
                  value={editDeparture}
                  onChange={(e) => setEditDeparture(e.target.value)}
                />
              </FormField>
            </div>
            <FormField id="ed-reason" label="Reason">
              <Input
                id="ed-reason"
                value={editReason}
                onChange={(e) => setEditReason(e.target.value)}
                placeholder="Guest requested stay extension"
              />
            </FormField>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={editReprice}
                onChange={(e) => setEditReprice(e.target.checked)}
                className="h-4 w-4 accent-primary"
              />
              Reprice stay and retain original price snapshot
            </label>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={editApplyCurrentPolicy}
                onChange={(e) => setEditApplyCurrentPolicy(e.target.checked)}
                className="h-4 w-4 accent-primary"
              />
              Re-pin reservation to the property&apos;s current operating policy (audited; otherwise existing agreed terms are kept)
            </label>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setEditOpen(false)}
                disabled={editMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={editMutation.isPending}>
                {editMutation.isPending ? "Updating…" : "Save changes"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
