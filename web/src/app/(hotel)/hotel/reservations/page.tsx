"use client";

import React, { Suspense, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Search } from "lucide-react";
import { api } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  formatBusinessDate,
  formatMoney,
  parseMajorToMinor,
  todayBusinessDate,
} from "@/lib/format";
import { useSession } from "@/lib/auth/session-context";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { PageHeader, DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import { CursorPaginationBar } from "@/components/shared/pagination-bar";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
} from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, SelectInput, Textarea } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

const DEFAULTS = {
  q: "",
  status: "",
  arrivalFrom: "",
  arrivalTo: "",
  sort: "arrival",
  cursor: "",
};

function HotelReservationsContent() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const { session, activeProperty, activePropertyId } = useSession();
  const tenantId = session?.tenantId ?? null;
  const queryClient = useQueryClient();

  const { values, setFilters, resetFilters } = useUrlFilters(DEFAULTS);
  const [cursorHistory, setCursorHistory] = useState<string[]>([]);
  const [createOpen, setCreateOpen] = useState(searchParams.get("new") === "1");

  // Walk-in / Direct reservation form state
  const today = todayBusinessDate();
  const [source, setSource] = useState<"walk_in" | "phone" | "corporate" | "other">("walk_in");
  const [arrival, setArrival] = useState(today);
  const [departure, setDeparture] = useState(addBusinessDays(today, 2));
  const [adults, setAdults] = useState("2");
  const [children, setChildren] = useState("0");
  const [guestFirstName, setGuestFirstName] = useState("");
  const [guestLastName, setGuestLastName] = useState("");
  const [guestEmail, setGuestEmail] = useState("");
  const [guestPhone, setGuestPhone] = useState("");
  const [selectedRoomTypeId, setSelectedRoomTypeId] = useState("");
  const [roomQuantity, setRoomQuantity] = useState("1");
  const [discountMajor, setDiscountMajor] = useState("0");
  const [specialRequests, setSpecialRequests] = useState("");

  const queryParams = {
    q: values.q || undefined,
    status: values.status || undefined,
    arrivalFrom: values.arrivalFrom || undefined,
    arrivalTo: values.arrivalTo || undefined,
    sort: (values.sort || undefined) as NonNullable<Parameters<typeof api.listReservations>[1]>["sort"],
    cursor: values.cursor || undefined,
    limit: 20,
  };

  const reservationsQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.reservations(tenantId, activePropertyId, queryParams)
      : ["disabled"],
    queryFn: () => api.listReservations(activePropertyId!, queryParams),
    enabled: Boolean(activePropertyId),
  });

  const roomTypesQuery = useQuery({
    queryKey: activePropertyId
      ? queryKeys.property.roomTypes(tenantId, activePropertyId)
      : ["disabled"],
    queryFn: () => api.listRoomTypes(activePropertyId!),
    enabled: Boolean(activePropertyId) && createOpen,
  });

  const createMutation = useMutation({
    mutationFn: () => {
      const currency = activeProperty?.currency ?? "USD";
      const discountMinor = parseMajorToMinor(discountMajor || "0", currency) ?? 0;
      return api.createStaffReservation(activePropertyId!, {
        source,
        arrival,
        departure,
        adults: Number(adults),
        children: Number(children),
        primaryGuest: {
          firstName: guestFirstName.trim(),
          lastName: guestLastName.trim(),
          email: guestEmail.trim(),
          phone: guestPhone.trim() || undefined,
        },
        roomLines: [
          {
            roomTypeId: selectedRoomTypeId,
            quantity: Number(roomQuantity),
          },
        ],
        discountMinor: discountMinor > 0 ? discountMinor : undefined,
        specialRequests: specialRequests.trim() || undefined,
      });
    },
    onSuccess: (created) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.property.all(tenantId, activePropertyId!),
      });
      setCreateOpen(false);
      router.push(`/hotel/reservations/${created.reservationId}`);
    },
  });

  if (!activePropertyId || !activeProperty) {
    return <EmptyState title="Select a property to manage reservations" />;
  }

  const items = reservationsQuery.data?.items ?? [];
  const nextCursor = reservationsQuery.data?.nextCursor ?? null;
  const roomTypes = roomTypesQuery.data?.items ?? [];
  const fieldErrors = isApiError(createMutation.error)
    ? createMutation.error.fieldErrors
    : {};

  return (
    <div className="space-y-5">
      <PageHeader
        title="Reservations"
        description={`Front-desk arrivals, in-house stays, and walk-ins for ${activeProperty.name}.`}
        actions={
          <Button
            onClick={() => {
              createMutation.reset();
              setCreateOpen(true);
            }}
          >
            <Plus className="h-4 w-4" aria-hidden="true" />
            New Walk-In / Direct Booking
          </Button>
        }
      />

      <div className="grid gap-3 rounded-lg border border-border bg-card p-4 sm:grid-cols-2 lg:grid-cols-6">
        <div className="space-y-1 lg:col-span-2">
          <label htmlFor="res-search" className="text-xs font-medium text-muted-foreground">
            Search reference or guest
          </label>
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              id="res-search"
              className="pl-8"
              placeholder="Booking ref, guest name, email…"
              value={values.q}
              onChange={(e) => {
                setCursorHistory([]);
                setFilters({ q: e.target.value });
              }}
            />
          </div>
        </div>
        <div className="space-y-1">
          <label htmlFor="res-status" className="text-xs font-medium text-muted-foreground">
            Stay status
          </label>
          <SelectInput
            id="res-status"
            value={values.status}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ status: e.target.value });
            }}
          >
            <option value="">All</option>
            <option value="confirmed">Confirmed</option>
            <option value="checked_in">Checked In</option>
            <option value="checked_out">Checked Out</option>
            <option value="cancelled">Cancelled</option>
            <option value="no_show">No-Show</option>
          </SelectInput>
        </div>
        <div className="space-y-1">
          <label htmlFor="res-from" className="text-xs font-medium text-muted-foreground">
            Arrival from
          </label>
          <DateInput
            id="res-from"
            value={values.arrivalFrom}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ arrivalFrom: e.target.value });
            }}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="res-to" className="text-xs font-medium text-muted-foreground">
            Arrival to
          </label>
          <DateInput
            id="res-to"
            value={values.arrivalTo}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ arrivalTo: e.target.value });
            }}
          />
        </div>
        <div className="flex items-end gap-2">
          <SelectInput
            aria-label="Sort reservations"
            value={values.sort}
            onChange={(e) => {
              setCursorHistory([]);
              setFilters({ sort: e.target.value });
            }}
          >
            {/* Values must match the API enum for ?sort (see api/openapi.yaml). */}
            <option value="arrival">Arrival (earliest)</option>
            <option value="-arrival">Arrival (latest)</option>
            <option value="departure">Departure (earliest)</option>
            <option value="-departure">Departure (latest)</option>
          </SelectInput>
          {(values.q || values.status || values.arrivalFrom || values.arrivalTo) && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setCursorHistory([]);
                resetFilters();
              }}
            >
              Reset
            </Button>
          )}
        </div>
      </div>

      {reservationsQuery.isLoading ? (
        <LoadingState label="Loading reservations…" />
      ) : reservationsQuery.error ? (
        <ErrorBanner
          error={reservationsQuery.error}
          onRetry={() => reservationsQuery.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          title="No reservations found"
          description="Create a walk-in booking or adjust your search filters."
          action={
            <Button onClick={() => setCreateOpen(true)}>
              New Walk-In Reservation
            </Button>
          }
        />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Reference</TableHead>
                <TableHead>Guest</TableHead>
                <TableHead>Stay Dates</TableHead>
                <TableHead>Rooms</TableHead>
                <TableHead>Stay / Payment</TableHead>
                <TableHead className="text-right">Confirmed Total</TableHead>
                <TableHead className="text-right">Action</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((r) => (
                <TableRow key={r.reservationId}>
                  <TableCell>
                    <div className="font-mono text-xs font-semibold">
                      {r.bookingReference}
                    </div>
                    <div className="text-[11px] capitalize text-muted-foreground">
                      {r.source.replace(/_/g, " ")}
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="font-medium">{r.primaryGuestName}</div>
                    {r.primaryGuestEmail && (
                      <div className="text-xs text-muted-foreground">
                        {r.primaryGuestEmail}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-xs">
                    {formatBusinessDate(r.arrival)} →{" "}
                    {formatBusinessDate(r.departure)}
                  </TableCell>
                  <TableCell className="text-xs">
                    {r.roomNumbers.length > 0
                      ? r.roomNumbers.map((n) => `#${n}`).join(", ")
                      : `${r.roomCount} room(s)`}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap gap-1">
                      <StatusBadge status={r.status} />
                      <StatusBadge status={r.paymentStatus} />
                    </div>
                  </TableCell>
                  <TableCell className="text-right font-medium">
                    {formatMoney(r.confirmedTotal)}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button asChild variant="outline" size="sm">
                      <Link href={`/hotel/reservations/${r.reservationId}`}>
                        Manage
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
            isFetching={reservationsQuery.isFetching}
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

      {/* Create Staff Walk-In / Direct Reservation Dialog */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>New Walk-In / Direct Reservation</DialogTitle>
            <DialogDescription>
              Allocates physical room inventory atomically and snapshots nightly pricing server-side.
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              createMutation.mutate();
            }}
          >
            {createMutation.isPending && (
              <PendingMutationBanner label="Checking inventory and confirming reservation…" />
            )}
            {createMutation.error && <ErrorBanner error={createMutation.error} />}

            <div className="grid gap-3 sm:grid-cols-3">
              <FormField id="wi-source" label="Booking source" required>
                <SelectInput
                  id="wi-source"
                  value={source}
                  onChange={(e) =>
                    setSource(
                      e.target.value as "walk_in" | "phone" | "corporate" | "other",
                    )
                  }
                >
                  <option value="walk_in">Walk-in</option>
                  <option value="phone">Phone</option>
                  <option value="corporate">Corporate</option>
                  <option value="other">Other</option>
                </SelectInput>
              </FormField>
              <FormField
                id="wi-arrival"
                label="Arrival"
                required
                error={fieldErrors.arrival}
              >
                <DateInput
                  id="wi-arrival"
                  required
                  value={arrival}
                  onChange={(e) => setArrival(e.target.value)}
                />
              </FormField>
              <FormField
                id="wi-departure"
                label="Departure"
                required
                error={fieldErrors.departure}
              >
                <DateInput
                  id="wi-departure"
                  required
                  value={departure}
                  onChange={(e) => setDeparture(e.target.value)}
                />
              </FormField>
            </div>

            <div className="grid gap-3 sm:grid-cols-3">
              <FormField id="wi-room-type" label="Room type" required>
                <SelectInput
                  id="wi-room-type"
                  required
                  value={selectedRoomTypeId}
                  onChange={(e) => setSelectedRoomTypeId(e.target.value)}
                >
                  <option value="">Select room type…</option>
                  {roomTypes.map((rt) => (
                    <option key={rt.roomTypeId} value={rt.roomTypeId}>
                      {rt.name} ({formatMoney(rt.baseRate)}/nt)
                    </option>
                  ))}
                </SelectInput>
              </FormField>
              <FormField id="wi-qty" label="Rooms" required>
                <Input
                  id="wi-qty"
                  type="number"
                  min={1}
                  max={10}
                  required
                  value={roomQuantity}
                  onChange={(e) => setRoomQuantity(e.target.value)}
                />
              </FormField>
              <FormField
                id="wi-discount"
                label={`Authorized discount (${activeProperty.currency})`}
                error={fieldErrors.discountMinor}
              >
                <Input
                  id="wi-discount"
                  value={discountMajor}
                  onChange={(e) => setDiscountMajor(e.target.value)}
                />
              </FormField>
            </div>

            <div className="grid gap-3 sm:grid-cols-2">
              <FormField
                id="wi-first"
                label="Guest first name"
                required
                error={fieldErrors["primaryGuest.firstName"]}
              >
                <Input
                  id="wi-first"
                  required
                  value={guestFirstName}
                  onChange={(e) => setGuestFirstName(e.target.value)}
                />
              </FormField>
              <FormField
                id="wi-last"
                label="Guest last name"
                required
                error={fieldErrors["primaryGuest.lastName"]}
              >
                <Input
                  id="wi-last"
                  required
                  value={guestLastName}
                  onChange={(e) => setGuestLastName(e.target.value)}
                />
              </FormField>
            </div>

            <div className="grid gap-3 sm:grid-cols-4">
              <FormField
                id="wi-email"
                label="Guest email"
                required
                className="sm:col-span-2"
                error={fieldErrors["primaryGuest.email"]}
              >
                <Input
                  id="wi-email"
                  type="email"
                  required
                  value={guestEmail}
                  onChange={(e) => setGuestEmail(e.target.value)}
                />
              </FormField>
              <FormField id="wi-adults" label="Adults" required>
                <Input
                  id="wi-adults"
                  type="number"
                  min={1}
                  max={20}
                  required
                  value={adults}
                  onChange={(e) => setAdults(e.target.value)}
                />
              </FormField>
              <FormField id="wi-children" label="Children">
                <Input
                  id="wi-children"
                  type="number"
                  min={0}
                  max={20}
                  value={children}
                  onChange={(e) => setChildren(e.target.value)}
                />
              </FormField>
            </div>

            <FormField id="wi-phone" label="Phone (optional)">
              <Input
                id="wi-phone"
                value={guestPhone}
                onChange={(e) => setGuestPhone(e.target.value)}
              />
            </FormField>

            <FormField id="wi-notes" label="Special requests">
              <Textarea
                id="wi-notes"
                rows={2}
                value={specialRequests}
                onChange={(e) => setSpecialRequests(e.target.value)}
              />
            </FormField>

            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setCreateOpen(false)}
                disabled={createMutation.isPending}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={createMutation.isPending}>
                {createMutation.isPending
                  ? "Confirming allocation…"
                  : "Create reservation"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export default function HotelReservationsPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading reservations…" />}>
      <HotelReservationsContent />
    </Suspense>
  );
}
