"use client";

import React, { useMemo, useState } from "react";
import Link from "next/link";
import { Calendar, LayoutGrid, List, Wrench } from "lucide-react";
import { addBusinessDays, formatBusinessDate } from "@/lib/format";
import type {
  CalendarAllocationInterval,
  CalendarOperationalInterval,
  CalendarRoomRow,
  PropertyCalendarResponse,
} from "@/lib/api/types";
import { StatusBadge } from "@/components/shared/status-badge";
import { EmptyState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";

function getDateRange(from: string, to: string): string[] {
  const days: string[] = [];
  let cursor = from;
  for (let i = 0; i < 31 && cursor <= to; i++) {
    days.push(cursor);
    cursor = addBusinessDays(cursor, 1);
  }
  return days;
}

/** Unconfirmed holds have no reservation, booking reference, or guest name yet. */
function allocationLabel(a: CalendarAllocationInterval): string {
  if (a.guestName) return a.guestName;
  return a.status === "hold" ? "Pending hold" : (a.bookingReference ?? "Reservation");
}

function findAllocationOnDate(
  allocations: CalendarAllocationInterval[],
  date: string,
): CalendarAllocationInterval | undefined {
  // Half-open [startDate, endDate)
  return allocations.find((a) => date >= a.startDate && date < a.endDate);
}

function findOperationalOnDate(
  intervals: CalendarOperationalInterval[],
  date: string,
): CalendarOperationalInterval | undefined {
  return intervals.find((i) => date >= i.startDate && date <= i.endDate);
}

export function RoomCalendarView({
  calendar,
  onSelectRoomStatus,
}: {
  calendar: PropertyCalendarResponse;
  onSelectRoomStatus?: (room: CalendarRoomRow) => void;
}) {
  const [viewMode, setViewMode] = useState<"auto" | "grid" | "list">("auto");
  const dates = useMemo(
    () => getDateRange(calendar.from, calendar.to),
    [calendar.from, calendar.to],
  );

  if (calendar.rooms.length === 0) {
    return (
      <EmptyState
        icon={<Calendar className="h-5 w-5" />}
        title="No rooms in this property yet"
        description="Add room types and physical rooms in Properties & Rooms to populate the calendar."
      />
    );
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-xs bg-sky-600" /> Confirmed
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-xs bg-emerald-600" /> Checked In
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-xs bg-amber-500" /> Hold / Cleaning
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-xs bg-rose-600" /> Maintenance / Out of Service
          </span>
        </div>

        <div className="flex items-center gap-1 rounded-md border border-border bg-card p-0.5">
          <Button
            size="sm"
            variant={viewMode === "grid" ? "default" : "ghost"}
            onClick={() => setViewMode("grid")}
            aria-pressed={viewMode === "grid"}
          >
            <LayoutGrid className="h-3.5 w-3.5" aria-hidden="true" />
            Grid
          </Button>
          <Button
            size="sm"
            variant={viewMode === "list" ? "default" : "ghost"}
            onClick={() => setViewMode("list")}
            aria-pressed={viewMode === "list"}
          >
            <List className="h-3.5 w-3.5" aria-hidden="true" />
            List
          </Button>
        </div>
      </div>

      {/* Desktop Grid View */}
      <div
        className={cn(
          viewMode === "list" && "hidden",
          viewMode === "auto" && "hidden md:block",
          viewMode === "grid" && "block",
        )}
      >
        <div className="overflow-x-auto rounded-lg border border-border bg-card">
          <table className="w-full border-collapse text-xs">
            <thead>
              <tr className="border-b border-border bg-secondary/70">
                <th
                  scope="col"
                  className="sticky left-0 z-10 min-w-[180px] border-r border-border bg-secondary/95 px-3 py-2.5 text-left font-semibold text-foreground"
                >
                  Room / Status
                </th>
                {dates.map((d) => (
                  <th
                    key={d}
                    scope="col"
                    className="min-w-[84px] border-r border-border/60 px-2 py-2 text-center font-medium text-muted-foreground last:border-r-0"
                  >
                    <div className="font-semibold text-foreground">
                      {d.slice(5)}
                    </div>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {calendar.rooms.map((room) => (
                <tr key={room.roomId} className="hover:bg-secondary/20">
                  <th
                    scope="row"
                    className="sticky left-0 z-10 border-r border-border bg-card px-3 py-2 text-left font-normal"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div>
                        <div className="font-semibold text-foreground">
                          #{room.roomNumber}
                        </div>
                        <div className="text-[11px] text-muted-foreground">
                          {room.roomTypeName}
                        </div>
                      </div>
                      <div className="flex items-center gap-1">
                        <StatusBadge
                          status={room.operationalStatus}
                          className="text-[10px] px-1.5"
                        />
                        {onSelectRoomStatus && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="h-6 w-6"
                            aria-label={`Change operational status for room ${room.roomNumber}`}
                            onClick={() => onSelectRoomStatus(room)}
                          >
                            <Wrench className="h-3 w-3" />
                          </Button>
                        )}
                      </div>
                    </div>
                  </th>
                  {dates.map((date) => {
                    const alloc = findAllocationOnDate(room.allocations, date);
                    const op = findOperationalOnDate(
                      room.operationalIntervals,
                      date,
                    );
                    return (
                      <td
                        key={date}
                        className="border-r border-border/50 p-1 align-top last:border-r-0"
                      >
                        <div className="flex min-h-[40px] flex-col gap-1">
                          {alloc && alloc.reservationId ? (
                            <Link
                              href={`/hotel/reservations/${alloc.reservationId}`}
                              className={cn(
                                "block truncate rounded-xs px-1.5 py-1 text-[11px] font-medium text-white transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                                alloc.status === "checked_in"
                                  ? "bg-emerald-600"
                                  : alloc.status === "hold"
                                    ? "bg-amber-500"
                                    : "bg-sky-600",
                              )}
                              title={`${allocationLabel(alloc)}${alloc.bookingReference ? ` (${alloc.bookingReference})` : ""} · ${alloc.startDate} to ${alloc.endDate}`}
                            >
                              {allocationLabel(alloc)}
                            </Link>
                          ) : alloc ? (
                            <span
                              className="block truncate rounded-xs bg-amber-500 px-1.5 py-1 text-[11px] font-medium text-white"
                              title={`${allocationLabel(alloc)} · ${alloc.startDate} to ${alloc.endDate}`}
                            >
                              {allocationLabel(alloc)}
                            </span>
                          ) : null}
                          {op && (
                            <div
                              className={cn(
                                "truncate rounded-xs px-1.5 py-0.5 text-[10px] font-medium",
                                op.status === "cleaning"
                                  ? "bg-amber-100 text-amber-900"
                                  : "bg-rose-100 text-rose-900",
                              )}
                              title={`${op.status}${op.reason ? `: ${op.reason}` : ""}`}
                            >
                              {op.status.replace(/_/g, " ")}
                            </div>
                          )}
                        </div>
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      {/* Responsive List View (always used on small screens in auto mode, or when selected) */}
      <div
        className={cn(
          "space-y-3",
          viewMode === "grid" && "hidden",
          viewMode === "auto" && "block md:hidden",
          viewMode === "list" && "block",
        )}
        aria-label="Room calendar list view"
      >
        {calendar.rooms.map((room) => (
          <Card key={room.roomId}>
            <CardHeader className="flex flex-row items-center justify-between gap-2 pb-3">
              <div>
                <CardTitle className="text-base">
                  Room #{room.roomNumber} · {room.roomTypeName}
                </CardTitle>
                {room.floorName && (
                  <p className="text-xs text-muted-foreground">
                    {room.floorName}
                  </p>
                )}
              </div>
              <div className="flex items-center gap-2">
                <StatusBadge status={room.operationalStatus} />
                {onSelectRoomStatus && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => onSelectRoomStatus(room)}
                  >
                    Status
                  </Button>
                )}
              </div>
            </CardHeader>
            <CardContent className="space-y-2 text-sm">
              {room.allocations.length === 0 &&
              room.operationalIntervals.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  Available across selected dates ({formatBusinessDate(calendar.from)}{" "}
                  – {formatBusinessDate(calendar.to)}).
                </p>
              ) : (
                <>
                  {room.allocations.map((a) => (
                    <div
                      key={a.allocationId}
                      className="flex items-center justify-between gap-2 rounded-md border border-border bg-secondary/30 px-3 py-2"
                    >
                      <div>
                        {a.reservationId ? (
                          <Link
                            href={`/hotel/reservations/${a.reservationId}`}
                            className="font-medium text-primary hover:underline"
                          >
                            {allocationLabel(a)}
                          </Link>
                        ) : (
                          <span className="font-medium">{allocationLabel(a)}</span>
                        )}
                        <div className="text-xs text-muted-foreground">
                          {a.bookingReference && (
                            <>
                              <span className="font-mono">{a.bookingReference}</span>{" "}
                              ·{" "}
                            </>
                          )}
                          {formatBusinessDate(a.startDate)} →{" "}
                          {formatBusinessDate(a.endDate)}
                        </div>
                      </div>
                      <StatusBadge status={a.status} />
                    </div>
                  ))}
                  {room.operationalIntervals.map((op) => (
                    <div
                      key={op.intervalId}
                      className="flex items-center justify-between gap-2 rounded-md border border-amber-200 bg-amber-50/70 px-3 py-2 text-xs"
                    >
                      <div>
                        <span className="font-semibold capitalize">
                          {op.status.replace(/_/g, " ")}
                        </span>
                        {op.reason && (
                          <span className="text-muted-foreground">
                            {" "}
                            — {op.reason}
                          </span>
                        )}
                      </div>
                      <span className="text-muted-foreground">
                        {op.startDate} → {op.endDate}
                      </span>
                    </div>
                  ))}
                </>
              )}
            </CardContent>
          </Card>
        ))}
      </div>
    </div>
  );
}
