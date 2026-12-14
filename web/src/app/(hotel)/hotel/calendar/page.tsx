"use client";

import React, { Suspense, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { api } from "@/lib/api/client";
import { queryKeys } from "@/lib/api/query-keys";
import { addBusinessDays, todayBusinessDate } from "@/lib/format";
import type { CalendarRoomRow, RoomOperationalStatus } from "@/lib/api/types";
import { useSession } from "@/lib/auth/session-context";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { EmptyState, ErrorBanner, LoadingState, SuccessBanner } from "@/components/shared/state-views";
import { RoomCalendarView } from "@/components/hotel/room-calendar-view";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput } from "@/components/ui/input";

function HotelCalendarContent() {
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const defaultFrom = todayBusinessDate();
  const defaultTo = addBusinessDays(defaultFrom, 13);
  const { values, setFilters } = useUrlFilters({
    from: defaultFrom,
    to: defaultTo,
  });

  const [selectedRoom, setSelectedRoom] = useState<CalendarRoomRow | null>(null);
  const [statusValue, setStatusValue] =
    useState<RoomOperationalStatus>("available");
  const [statusStartDate, setStatusStartDate] = useState("");
  const [statusEndDate, setStatusEndDate] = useState("");
  const [statusReason, setStatusReason] = useState("");
  const [notice, setNotice] = useState<string | null>(null);

  const calendarQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.calendar(tenantId, activePropertyId, {
          from: values.from,
          to: values.to,
        })
      : ["disabled"],
    queryFn: () =>
      api.getPropertyCalendar(activePropertyId!, {
        from: values.from,
        to: values.to,
      }),
    enabled: Boolean(activePropertyId),
  });

  const statusMutation = useMutation({
    mutationFn: () => {
      const hasDateRange =
        statusValue === "maintenance" || statusValue === "out_of_service";
      return api.updateRoomStatus(activePropertyId!, selectedRoom!.roomId, {
        status: statusValue,
        startDate: hasDateRange && statusStartDate ? statusStartDate : undefined,
        endDate: hasDateRange && statusEndDate ? statusEndDate : undefined,
        reason: statusReason.trim() || undefined,
      });
    },
    onSuccess: () => {
      setSelectedRoom(null);
      setStatusStartDate("");
      setStatusEndDate("");
      setStatusReason("");
      setNotice("Room operational state updated.");
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.all(tenantId, activePropertyId!),
      });
    },
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to view the room calendar" />;
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="Room & Reservation Calendar"
        description={`${activeProperty.name} · Property-local dates (${activeProperty.timeZone})`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                setFilters({
                  from: addBusinessDays(values.from, -7),
                  to: addBusinessDays(values.to, -7),
                })
              }
            >
              <ChevronLeft className="h-4 w-4" aria-hidden="true" />
              Prev 7d
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                setFilters({
                  from: defaultFrom,
                  to: defaultTo,
                })
              }
            >
              Today
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                setFilters({
                  from: addBusinessDays(values.from, 7),
                  to: addBusinessDays(values.to, 7),
                })
              }
            >
              Next 7d
              <ChevronRight className="h-4 w-4" aria-hidden="true" />
            </Button>
          </div>
        }
      />

      {notice && <SuccessBanner message={notice} />}

      <div className="flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-4">
        <FormField id="cal-from" label="From date">
          <DateInput
            id="cal-from"
            value={values.from}
            onChange={(e) => setFilters({ from: e.target.value })}
          />
        </FormField>
        <FormField id="cal-to" label="To date">
          <DateInput
            id="cal-to"
            value={values.to}
            onChange={(e) => setFilters({ to: e.target.value })}
          />
        </FormField>
      </div>

      {calendarQuery.isLoading ? (
        <LoadingState label="Loading room calendar…" />
      ) : calendarQuery.error ? (
        <ErrorBanner
          error={calendarQuery.error}
          onRetry={() => calendarQuery.refetch()}
        />
      ) : calendarQuery.data ? (
        <RoomCalendarView
          calendar={calendarQuery.data}
          onSelectRoomStatus={(room) => {
            setSelectedRoom(room);
            setStatusValue(room.operationalStatus);
            setStatusStartDate("");
            setStatusEndDate("");
            setStatusReason("");
            statusMutation.reset();
          }}
        />
      ) : null}

      <Dialog
        open={Boolean(selectedRoom)}
        onOpenChange={(open) => !open && setSelectedRoom(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              Update Room #{selectedRoom?.roomNumber} Status
            </DialogTitle>
            <DialogDescription>
              Operational state is tracked independently of future reservations.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              statusMutation.mutate();
            }}
          >
            {statusMutation.error && <ErrorBanner error={statusMutation.error} />}
            <FormField id="cal-op-status" label="Operational status" required>
              <SelectInput
                id="cal-op-status"
                value={statusValue}
                onChange={(e) =>
                  setStatusValue(e.target.value as RoomOperationalStatus)
                }
              >
                <option value="available">Available</option>
                <option value="cleaning">Cleaning</option>
                <option value="maintenance">Maintenance</option>
                <option value="out_of_service">Out of Service</option>
              </SelectInput>
            </FormField>
            {(statusValue === "maintenance" ||
              statusValue === "out_of_service") && (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField id="cal-op-start" label="From business date">
                  <DateInput
                    id="cal-op-start"
                    value={statusStartDate}
                    onChange={(e) => setStatusStartDate(e.target.value)}
                  />
                </FormField>
                <FormField id="cal-op-end" label="Until business date">
                  <DateInput
                    id="cal-op-end"
                    value={statusEndDate}
                    onChange={(e) => setStatusEndDate(e.target.value)}
                  />
                </FormField>
              </div>
            )}
            <FormField id="cal-op-reason" label="Reason">
              <Input
                id="cal-op-reason"
                value={statusReason}
                onChange={(e) => setStatusReason(e.target.value)}
                placeholder="Housekeeping complete / maintenance details"
              />
            </FormField>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setSelectedRoom(null)}
                disabled={statusMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={statusMutation.isPending}>
                {statusMutation.isPending ? "Saving…" : "Update status"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export default function HotelCalendarPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading calendar…" />}>
      <HotelCalendarContent />
    </Suspense>
  );
}
