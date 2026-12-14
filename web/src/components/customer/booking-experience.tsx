"use client";

import React, { useCallback, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  CheckCircle2,
  CreditCard,
  MapPin,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { api, pollAsyncOperation } from "@/lib/api/client";
import { isApiError } from "@/lib/api/problem";
import { queryKeys } from "@/lib/api/query-keys";
import {
  addBusinessDays,
  diffBusinessDays,
  formatBusinessDate,
  formatMoney,
  todayBusinessDate,
} from "@/lib/format";
import { createIdempotencyKey } from "@/lib/utils";
import { storeLookupPrefill } from "@/lib/lookup-prefill";
import type {
  CreateHoldResponse,
  CreatePublicBookingResponse,
  UUID,
} from "@/lib/api/types";
import { DateInput } from "@/components/shared/page-header";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import {
  EmptyState,
  ErrorBanner,
  LoadingState,
  PendingMutationBanner,
} from "@/components/shared/state-views";
import { HoldCountdown } from "@/components/customer/hold-countdown";
import {
  AgreedTermsSummary,
  TaxBreakdownList,
} from "@/components/customer/policy-terms-card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input, SelectInput, Textarea } from "@/components/ui/input";

export interface CustomerBookingExperienceProps {
  slug: string;
  initialArrival?: string;
  initialDeparture?: string;
  initialAdults?: number;
  initialChildren?: number;
}

export function CustomerBookingExperience({
  slug,
  initialArrival,
  initialDeparture,
  initialAdults = 2,
  initialChildren = 0,
}: CustomerBookingExperienceProps) {
  const defaultArrival = initialArrival || addBusinessDays(todayBusinessDate(), 1);
  const defaultDeparture = initialDeparture || addBusinessDays(defaultArrival, 2);

  // Search form state
  const [arrival, setArrival] = useState(defaultArrival);
  const [departure, setDeparture] = useState(defaultDeparture);
  const [adults, setAdults] = useState(String(initialAdults));
  const [children, setChildren] = useState(String(initialChildren));
  const [searchSubmitted, setSearchSubmitted] = useState(true);

  // Multi-room selection state: roomTypeId -> quantity
  const [selection, setSelection] = useState<Record<UUID, number>>({});

  // Hold & Checkout state (guest details preserved across recoverable errors & hold expiry!)
  const [activeHold, setActiveHold] = useState<CreateHoldResponse | null>(null);
  const [holdExpired, setHoldExpired] = useState(false);

  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [email, setEmail] = useState("");
  const [phone, setPhone] = useState("");
  const [specialRequests, setSpecialRequests] = useState("");
  const [additionalGuests, setAdditionalGuests] = useState<
    Array<{ firstName: string; lastName: string }>
  >([]);
  const [paymentMethod, setPaymentMethod] = useState<
    "simulated_card" | "pay_at_property"
  >("simulated_card");
  const [simulatorToken, setSimulatorToken] = useState<
    "sim_approve" | "sim_async_approve" | "sim_async_decline" | "sim_decline"
  >("sim_approve");

  const [pendingNote, setPendingNote] = useState<string | null>(null);
  // Once the API commits the reservation the booking reference is kept, whatever happens to the
  // payment afterwards. The payment outcome is tracked separately because the two lifecycles differ.
  const [confirmation, setConfirmation] =
    useState<CreatePublicBookingResponse | null>(null);
  const [paymentOutcome, setPaymentOutcome] = useState<PaymentOutcome>({
    kind: "none",
  });
  const router = useRouter();

  const checkoutIdempotencyKeyRef = useRef<string>(createIdempotencyKey("chk"));

  const propertyQuery = useQuery({
    queryKey: queryKeys.publicBooking.property(slug),
    queryFn: () => api.getPublicProperty(slug),
  });

  const validDates =
    Boolean(arrival) && Boolean(departure) && departure > arrival;

  const availabilityParams = {
    arrival,
    departure,
    adults: Math.max(1, Number(adults) || 1),
    children: Math.max(0, Number(children) || 0),
  };

  const availabilityQuery = useQuery({
    queryKey: queryKeys.publicBooking.availability(slug, availabilityParams),
    queryFn: () => api.getPublicAvailability(slug, availabilityParams),
    enabled: Boolean(propertyQuery.data) && searchSubmitted && validDates,
  });

  const selectedRoomLines = useMemo(
    () =>
      Object.entries(selection)
        .filter(([, qty]) => qty > 0)
        .map(([roomTypeId, quantity]) => ({ roomTypeId, quantity })),
    [selection],
  );

  const holdMutation = useMutation({
    mutationFn: () =>
      api.createPublicHold(slug, {
        arrival,
        departure,
        adults: availabilityParams.adults,
        children: availabilityParams.children,
        roomLines: selectedRoomLines,
      }),
    onSuccess: (hold) => {
      setActiveHold(hold);
      setHoldExpired(false);
      checkoutIdempotencyKeyRef.current = createIdempotencyKey("chk");
      bookingMutation.reset();
    },
  });

  const bookingMutation = useMutation({
    mutationFn: async () => {
      if (!activeHold) throw new Error("No active hold");
      setPendingNote("Submitting checkout with idempotency protection…");
      const res = await api.createPublicBooking(
        slug,
        {
          holdToken: activeHold.holdToken,
          primaryGuest: {
            firstName: firstName.trim(),
            lastName: lastName.trim(),
            email: email.trim(),
            phone: phone.trim() || undefined,
          },
          additionalGuests: additionalGuests.filter(
            (g) => g.firstName.trim() || g.lastName.trim(),
          ),
          specialRequests: specialRequests.trim() || undefined,
          payment:
            paymentMethod === "simulated_card"
              ? { method: "simulated_card", simulatorToken }
              : { method: "pay_at_property" },
        },
        checkoutIdempotencyKeyRef.current,
      );

      return {
        status: res.status,
        data: {
          ...res.data,
          agreedTerms: res.data.agreedTerms ?? activeHold.policy,
          taxBreakdown: res.data.taxBreakdown ?? activeHold.taxBreakdown,
        },
        guestEmail: email.trim(),
      };
    },
    onSettled: () => {
      setPendingNote(null);
    },
    onError: (err) => {
      if (isApiError(err) && err.code === "HOLD_EXPIRED") {
        setHoldExpired(true);
      }
      // Always rotate idempotency key only if user changes payload after a non-retryable validation error
      if (isApiError(err) && err.status === 422) {
        checkoutIdempotencyKeyRef.current = createIdempotencyKey("chk");
      }
    },
    onSuccess: ({ status, data, guestEmail }) => {
      // The reservation is committed and the hold consumed: show the reference immediately.
      setConfirmation(data);
      setActiveHold(null);
      setPaymentOutcome(initialPaymentOutcome(data));
      if (status === 202 && data.statusUrl) {
        void followAsyncPayment(data, data.statusUrl, guestEmail);
      }
    },
  });

  // Polls an asynchronous payment, then refreshes the reservation's payment state from the API.
  const followAsyncPayment = async (
    booking: CreatePublicBookingResponse,
    statusUrl: string,
    guestEmail: string,
  ) => {
    try {
      const op = await pollAsyncOperation(statusUrl);
      if (op.status === "succeeded") {
        setPaymentOutcome({ kind: "succeeded" });
      } else if (op.status === "failed") {
        setPaymentOutcome({
          kind: "failed",
          detail: op.error?.detail ?? "The payment was declined.",
        });
      } else {
        setPaymentOutcome({ kind: "pending" });
        return;
      }
    } catch {
      setPaymentOutcome({ kind: "pending" });
      return;
    }
    try {
      const fresh = await api.lookupPublicReservation({
        bookingReference: booking.bookingReference,
        email: guestEmail,
      });
      setConfirmation((cur) =>
        cur && cur.bookingReference === booking.bookingReference
          ? {
              ...cur,
              paymentState: fresh.paymentState,
              reservationState: fresh.reservationState,
              agreedTerms: fresh.agreedTerms ?? cur.agreedTerms,
            }
          : cur,
      );
    } catch {
      // Keep the outcome from the payment operation; lookup is only a refresh.
    }
  };

  const handleHoldExpired = useCallback(() => {
    setHoldExpired(true);
  }, []);

  const handleRecheckAvailability = async () => {
    setActiveHold(null);
    setHoldExpired(false);
    bookingMutation.reset();
    await availabilityQuery.refetch();
  };

  if (propertyQuery.isLoading) {
    return <LoadingState label="Loading hotel details…" />;
  }

  if (propertyQuery.error) {
    return (
      <ErrorBanner
        error={propertyQuery.error}
        title="Could not load hotel"
        onRetry={() => propertyQuery.refetch()}
      />
    );
  }

  const property = propertyQuery.data;
  if (!property) {
    return <EmptyState title="Hotel not found" />;
  }

  // Confirmed Booking State
  if (confirmation) {
    return (
      <Card className="mx-auto max-w-2xl">
        <CardHeader>
          <div className="mb-2 flex h-11 w-11 items-center justify-center rounded-full bg-emerald-100 text-emerald-700">
            <CheckCircle2 className="h-6 w-6" aria-hidden="true" />
          </div>
          <CardTitle className="text-2xl">Booking Confirmed</CardTitle>
          <CardDescription>
            Save your booking reference below to look up or manage your stay at{" "}
            {confirmation.propertyName}.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-5">
          <div className="rounded-lg border border-emerald-200 bg-emerald-50/70 p-4 text-center">
            <div className="text-xs font-medium uppercase tracking-wider text-emerald-800">
              Booking Reference
            </div>
            <div className="mt-1 font-mono text-2xl font-bold tracking-wider text-emerald-950">
              {confirmation.bookingReference}
            </div>
          </div>

          <PaymentOutcomeNotice outcome={paymentOutcome} />

          <dl className="grid gap-3 rounded-lg border border-border bg-secondary/30 p-4 text-sm sm:grid-cols-2">
            <div>
              <dt className="text-xs text-muted-foreground">Stay Dates</dt>
              <dd className="font-medium">
                {formatBusinessDate(confirmation.arrival)} →{" "}
                {formatBusinessDate(confirmation.departure)}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Confirmed Total</dt>
              <dd className="text-base font-bold">
                {formatMoney(confirmation.confirmedTotal)}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Reservation State</dt>
              <dd className="mt-1">
                <StatusBadge status={confirmation.reservationState} />
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Payment State</dt>
              <dd className="mt-1">
                <StatusBadge
                  status={
                    paymentOutcome.kind === "processing"
                      ? "pending"
                      : paymentOutcome.kind === "failed"
                        ? "failed"
                        : confirmation.paymentState
                  }
                />
              </dd>
            </div>
          </dl>

          <TaxBreakdownList lines={confirmation.taxBreakdown} />

          <AgreedTermsSummary
            terms={confirmation.agreedTerms}
            currency={confirmation.confirmedTotal.currency}
            heading="Agreed Booking Terms"
          />

          <div className="flex flex-wrap gap-3">
            <Button
              onClick={() => {
                // Hand the reference and email to the lookup page without putting them in the URL.
                storeLookupPrefill({
                  bookingReference: confirmation.bookingReference,
                  email: email.trim(),
                });
                router.push("/lookup");
              }}
            >
              Open Reservation Lookup
            </Button>
            <Button
              variant="outline"
              onClick={() => {
                setConfirmation(null);
                setPaymentOutcome({ kind: "none" });
                setSelection({});
                availabilityQuery.refetch();
              }}
            >
              Book another stay
            </Button>
          </div>
        </CardContent>
      </Card>
    );
  }

  const bookingFieldErrors = isApiError(bookingMutation.error)
    ? bookingMutation.error.fieldErrors
    : {};

  return (
    <div className="space-y-6">
      {/* Hotel Header */}
      <section className="rounded-xl border border-border bg-card p-6 shadow-2xs">
        <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div className="space-y-1.5">
            <h1 className="text-2xl font-bold tracking-tight sm:text-3xl">
              {property.name}
            </h1>
            {property.address && (
              <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
                <MapPin className="h-4 w-4 shrink-0" aria-hidden="true" />
                {property.address}
              </p>
            )}
            {property.description && (
              <p className="max-w-2xl text-sm text-muted-foreground">
                {property.description}
              </p>
            )}
          </div>
          <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
            <Badge variant="secondary">{property.currency}</Badge>
            <Badge variant="secondary">{property.timeZone}</Badge>
            {property.checkInTime && (
              <Badge variant="outline">Check-in {property.checkInTime}</Badge>
            )}
          </div>
        </div>
      </section>

      {/* Active Hold Checkout Flow */}
      {activeHold ? (
        <div className="grid gap-6 lg:grid-cols-3">
          <div className="space-y-5 lg:col-span-2">
            <HoldCountdown
              expiresAt={activeHold.expiresAt}
              onExpire={handleHoldExpired}
            />

            {holdExpired && (
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-rose-200 bg-rose-50 p-4 text-sm text-rose-900">
                <span>
                  Your entered guest details have been preserved. Recheck live availability to create a fresh hold.
                </span>
                <Button
                  size="sm"
                  onClick={handleRecheckAvailability}
                >
                  <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                  Recheck availability
                </Button>
              </div>
            )}

            {pendingNote && <PendingMutationBanner label={pendingNote} />}

            {bookingMutation.error && (
              <ErrorBanner
                error={bookingMutation.error}
                onRetry={
                  isApiError(bookingMutation.error) &&
                  bookingMutation.error.requiresStateRefresh
                    ? handleRecheckAvailability
                    : undefined
                }
                retryLabel="Recheck availability"
              />
            )}

            <Card>
              <CardHeader>
                <CardTitle>Guest &amp; Payment Details</CardTitle>
                <CardDescription>
                  Complete checkout before your timed hold expires. Recoverable errors keep all form values intact.
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form
                  className="space-y-5"
                  onSubmit={(e) => {
                    e.preventDefault();
                    bookingMutation.mutate();
                  }}
                >
                  <div className="grid gap-4 sm:grid-cols-2">
                    <FormField
                      id="guest-first"
                      label="First name"
                      required
                      error={bookingFieldErrors["primaryGuest.firstName"]}
                    >
                      <Input
                        id="guest-first"
                        required
                        autoComplete="given-name"
                        value={firstName}
                        onChange={(e) => setFirstName(e.target.value)}
                        hasError={Boolean(
                          bookingFieldErrors["primaryGuest.firstName"],
                        )}
                      />
                    </FormField>
                    <FormField
                      id="guest-last"
                      label="Last name"
                      required
                      error={bookingFieldErrors["primaryGuest.lastName"]}
                    >
                      <Input
                        id="guest-last"
                        required
                        autoComplete="family-name"
                        value={lastName}
                        onChange={(e) => setLastName(e.target.value)}
                        hasError={Boolean(
                          bookingFieldErrors["primaryGuest.lastName"],
                        )}
                      />
                    </FormField>
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    <FormField
                      id="guest-email"
                      label="Email address"
                      required
                      hint="Required later to look up your reservation."
                      error={bookingFieldErrors["primaryGuest.email"]}
                    >
                      <Input
                        id="guest-email"
                        type="email"
                        required
                        autoComplete="email"
                        value={email}
                        onChange={(e) => setEmail(e.target.value)}
                        hasError={Boolean(
                          bookingFieldErrors["primaryGuest.email"],
                        )}
                      />
                    </FormField>
                    <FormField
                      id="guest-phone"
                      label="Phone (optional)"
                      error={bookingFieldErrors["primaryGuest.phone"]}
                    >
                      <Input
                        id="guest-phone"
                        type="tel"
                        autoComplete="tel"
                        value={phone}
                        onChange={(e) => setPhone(e.target.value)}
                      />
                    </FormField>
                  </div>

                  {/* Additional Group Guests */}
                  <div className="space-y-2 rounded-md border border-border p-3">
                    <div className="flex items-center justify-between">
                      <span className="text-sm font-medium">
                        Additional Guests (optional)
                      </span>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          setAdditionalGuests((g) => [
                            ...g,
                            { firstName: "", lastName: "" },
                          ])
                        }
                      >
                        <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                        Add guest
                      </Button>
                    </div>
                    {additionalGuests.map((guest, idx) => (
                      <div
                        key={idx}
                        className="flex flex-col gap-2 sm:flex-row sm:items-center"
                      >
                        <Input
                          aria-label={`Additional guest ${idx + 1} first name`}
                          placeholder="First name"
                          value={guest.firstName}
                          onChange={(e) =>
                            setAdditionalGuests((list) =>
                              list.map((item, i) =>
                                i === idx
                                  ? { ...item, firstName: e.target.value }
                                  : item,
                              ),
                            )
                          }
                        />
                        <Input
                          aria-label={`Additional guest ${idx + 1} last name`}
                          placeholder="Last name"
                          value={guest.lastName}
                          onChange={(e) =>
                            setAdditionalGuests((list) =>
                              list.map((item, i) =>
                                i === idx
                                  ? { ...item, lastName: e.target.value }
                                  : item,
                              ),
                            )
                          }
                        />
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={`Remove additional guest ${idx + 1}`}
                          onClick={() =>
                            setAdditionalGuests((list) =>
                              list.filter((_, i) => i !== idx),
                            )
                          }
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </div>
                    ))}
                  </div>

                  <FormField id="guest-requests" label="Special requests">
                    <Textarea
                      id="guest-requests"
                      rows={2}
                      value={specialRequests}
                      onChange={(e) => setSpecialRequests(e.target.value)}
                      placeholder="Late arrival, adjoining rooms, dietary notes…"
                    />
                  </FormField>

                  {/* Simulated Payment Section */}
                  <div className="space-y-3 rounded-lg border border-border bg-secondary/30 p-4">
                    <div className="flex items-center gap-2 text-sm font-semibold">
                      <CreditCard className="h-4 w-4 text-primary" aria-hidden="true" />
                      Payment Method
                    </div>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <FormField id="pay-method-select" label="Method">
                        <SelectInput
                          id="pay-method-select"
                          value={paymentMethod}
                          onChange={(e) =>
                            setPaymentMethod(
                              e.target.value as
                                | "simulated_card"
                                | "pay_at_property",
                            )
                          }
                        >
                          <option value="simulated_card">
                            Online Payment (POC Simulator)
                          </option>
                          <option value="pay_at_property">
                            Pay at Property
                          </option>
                        </SelectInput>
                      </FormField>

                      {paymentMethod === "simulated_card" && (
                        <FormField
                          id="sim-token"
                          label="Simulator test token"
                        >
                          <SelectInput
                            id="sim-token"
                            value={simulatorToken}
                            onChange={(e) =>
                              setSimulatorToken(
                                e.target.value as
                                  | "sim_approve"
                                  | "sim_async_approve"
                                  | "sim_async_decline"
                                  | "sim_decline",
                              )
                            }
                          >
                            <option value="sim_approve">
                              sim_approve — Instant capture
                            </option>
                            <option value="sim_async_approve">
                              sim_async_approve — Async 202 settlement
                            </option>
                            <option value="sim_async_decline">
                              sim_async_decline — Async 202, then declined
                            </option>
                            <option value="sim_decline">
                              sim_decline — Test payment failure
                            </option>
                          </SelectInput>
                        </FormField>
                      )}
                    </div>
                  </div>

                  {/* Checkout Terms Agreement Summary */}
                  {activeHold.policy && (
                    <AgreedTermsSummary
                      terms={activeHold.policy}
                      currency={activeHold.grandTotal.currency}
                      heading="Cancellation, No-Show & Tax Terms"
                    />
                  )}

                  <div className="flex flex-wrap items-center justify-between gap-3 pt-2">
                    <Button
                      variant="outline"
                      onClick={handleRecheckAvailability}
                      disabled={bookingMutation.isPending}
                    >
                      Change rooms or dates
                    </Button>
                    <Button
                      type="submit"
                      size="lg"
                      disabled={holdExpired || bookingMutation.isPending}
                    >
                      {bookingMutation.isPending
                        ? "Confirming booking…"
                        : `Confirm Booking (${formatMoney(activeHold.grandTotal)})`}
                    </Button>
                  </div>
                </form>
              </CardContent>
            </Card>
          </div>

          {/* Itemized Hold Quote Summary */}
          <Card className="h-fit">
            <CardHeader>
              <CardTitle>Itemized Quote</CardTitle>
              <CardDescription>
                {formatBusinessDate(activeHold.arrival)} →{" "}
                {formatBusinessDate(activeHold.departure)}
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-3 text-sm">
              <ul className="divide-y divide-border">
                {activeHold.lines.map((line) => (
                  <li
                    key={line.roomTypeId}
                    className="flex items-center justify-between py-2"
                  >
                    <div>
                      <div className="font-medium">{line.roomTypeName}</div>
                      <div className="text-xs text-muted-foreground">
                        {line.quantity} room{line.quantity === 1 ? "" : "s"} ×{" "}
                        {line.nights} night{line.nights === 1 ? "" : "s"}
                      </div>
                    </div>
                    <div className="font-medium">
                      {formatMoney(line.subtotal)}
                    </div>
                  </li>
                ))}
              </ul>
              <div className="space-y-1 border-t border-border pt-3 text-xs text-muted-foreground">
                <div className="flex justify-between">
                  <span>Rooms subtotal</span>
                  <span>{formatMoney(activeHold.roomSubtotal)}</span>
                </div>
                <div className="flex justify-between">
                  <span>Fees</span>
                  <span>{formatMoney(activeHold.feesTotal)}</span>
                </div>
                <div className="flex justify-between">
                  <span>Taxes</span>
                  <span>{formatMoney(activeHold.taxTotal)}</span>
                </div>
              </div>
              <TaxBreakdownList lines={activeHold.taxBreakdown} />
              <div className="flex justify-between border-t border-border pt-3 text-base font-bold">
                <span>Total</span>
                <span>{formatMoney(activeHold.grandTotal)}</span>
              </div>
              {activeHold.policy && (
                <p className="text-[11px] text-muted-foreground">
                  {activeHold.policy.tax.mode === "inclusive"
                    ? "Room total includes applicable taxes."
                    : "Applicable taxes are itemized above."}{" "}
                  Terms pinned under{" "}
                  <span className="font-mono">
                    v{activeHold.policy.versionNo}
                  </span>{" "}
                  ({activeHold.policy.timeZone}).
                </p>
              )}
            </CardContent>
          </Card>
        </div>
      ) : (
        /* Availability Search & Multi-Room Selection */
        <div className="space-y-6">
          <Card>
            <CardContent className="pt-5">
              <form
                className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  setSearchSubmitted(true);
                  setSelection({});
                  availabilityQuery.refetch();
                }}
              >
                <FormField id="bk-arrival" label="Check-in" required>
                  <DateInput
                    id="bk-arrival"
                    required
                    value={arrival}
                    onChange={(e) => setArrival(e.target.value)}
                  />
                </FormField>
                <FormField
                  id="bk-departure"
                  label="Check-out"
                  required
                  error={
                    arrival && departure && departure <= arrival
                      ? "Departure must be after arrival"
                      : undefined
                  }
                >
                  <DateInput
                    id="bk-departure"
                    required
                    value={departure}
                    onChange={(e) => setDeparture(e.target.value)}
                  />
                </FormField>
                <FormField id="bk-adults" label="Adults" required>
                  <Input
                    id="bk-adults"
                    type="number"
                    min={1}
                    max={20}
                    required
                    value={adults}
                    onChange={(e) => setAdults(e.target.value)}
                  />
                </FormField>
                <FormField id="bk-children" label="Children">
                  <Input
                    id="bk-children"
                    type="number"
                    min={0}
                    max={20}
                    value={children}
                    onChange={(e) => setChildren(e.target.value)}
                  />
                </FormField>
                <div className="flex items-end">
                  <Button
                    type="submit"
                    className="w-full"
                    disabled={!validDates || availabilityQuery.isFetching}
                  >
                    {availabilityQuery.isFetching
                      ? "Checking…"
                      : "Search availability"}
                  </Button>
                </div>
              </form>
            </CardContent>
          </Card>

          {holdMutation.error && <ErrorBanner error={holdMutation.error} />}

          {availabilityQuery.isLoading ? (
            <LoadingState label="Searching live room availability…" />
          ) : availabilityQuery.error ? (
            <ErrorBanner
              error={availabilityQuery.error}
              onRetry={() => availabilityQuery.refetch()}
            />
          ) : availabilityQuery.data ? (
            <div className="grid gap-6 lg:grid-cols-3">
              <div className="space-y-4 lg:col-span-2">
                {availabilityQuery.data.roomTypes.length === 0 ? (
                  <EmptyState
                    title="No rooms available for these dates"
                    description="Try selecting different check-in or check-out dates."
                  />
                ) : (
                  availabilityQuery.data.roomTypes.map((rt) => {
                    const qty = selection[rt.roomTypeId] ?? 0;
                    return (
                      <Card key={rt.roomTypeId}>
                        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                          <div className="space-y-1">
                            <CardTitle>{rt.roomTypeName}</CardTitle>
                            <CardDescription>
                              Up to {rt.maxOccupancy} guest
                              {rt.maxOccupancy === 1 ? "" : "s"} ·{" "}
                              {rt.availableCount > 0
                                ? `${rt.availableCount} available`
                                : "Sold out"}
                            </CardDescription>
                            {rt.amenities.length > 0 && (
                              <div className="flex flex-wrap gap-1 pt-1">
                                {rt.amenities.map((a) => (
                                  <Badge key={a} variant="secondary">
                                    {a}
                                  </Badge>
                                ))}
                              </div>
                            )}
                          </div>
                          <div className="text-left sm:text-right">
                            <div className="text-xl font-bold">
                              {formatMoney(rt.totalPerRoom)}
                            </div>
                            <div className="text-xs text-muted-foreground">
                              for {availabilityQuery.data.nights} night
                              {availabilityQuery.data.nights === 1 ? "" : "s"}
                            </div>
                          </div>
                        </CardHeader>
                        <CardContent className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
                          <div className="text-xs text-muted-foreground">
                            {rt.nightlyBreakdown.length > 0 &&
                              `From ${formatMoney(rt.nightlyBreakdown[0].rate)}/night`}
                          </div>
                          <div className="flex items-center gap-2">
                            <label
                              htmlFor={`qty-${rt.roomTypeId}`}
                              className="text-xs font-medium text-muted-foreground"
                            >
                              Rooms
                            </label>
                            <SelectInput
                              id={`qty-${rt.roomTypeId}`}
                              className="w-24"
                              disabled={rt.availableCount === 0}
                              value={String(qty)}
                              onChange={(e) =>
                                setSelection((prev) => ({
                                  ...prev,
                                  [rt.roomTypeId]: Number(e.target.value),
                                }))
                              }
                            >
                              {Array.from(
                                { length: Math.min(rt.availableCount, 10) + 1 },
                                (_, i) => (
                                  <option key={i} value={i}>
                                    {i}
                                  </option>
                                ),
                              )}
                            </SelectInput>
                          </div>
                        </CardContent>
                      </Card>
                    );
                  })
                )}
              </div>

              {/* Multi-Room Cart Summary */}
              <Card className="h-fit">
                <CardHeader>
                  <CardTitle>Your Selection</CardTitle>
                  <CardDescription>
                    {formatBusinessDate(arrival)} → {formatBusinessDate(departure)}{" "}
                    ({diffBusinessDays(arrival, departure)} night
                    {diffBusinessDays(arrival, departure) === 1 ? "" : "s"})
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  {selectedRoomLines.length === 0 ? (
                    <p className="text-sm text-muted-foreground">
                      Select one or more room types to reserve inventory and proceed to checkout.
                    </p>
                  ) : (
                    <>
                      <ul className="space-y-2 text-sm">
                        {selectedRoomLines.map((line) => {
                          const rt = availabilityQuery.data.roomTypes.find(
                            (r) => r.roomTypeId === line.roomTypeId,
                          );
                          if (!rt) return null;
                          return (
                            <li
                              key={line.roomTypeId}
                              className="flex items-center justify-between"
                            >
                              <span>
                                {line.quantity}× {rt.roomTypeName}
                              </span>
                              <span className="font-medium">
                                {formatMoney({
                                  amountMinor:
                                    rt.totalPerRoom.amountMinor * line.quantity,
                                  currency: rt.totalPerRoom.currency,
                                })}
                              </span>
                            </li>
                          );
                        })}
                      </ul>
                      <Button
                        className="w-full"
                        size="lg"
                        disabled={holdMutation.isPending}
                        onClick={() => holdMutation.mutate()}
                      >
                        {holdMutation.isPending
                          ? "Reserving rooms…"
                          : "Continue to Checkout"}
                      </Button>
                    </>
                  )}
                </CardContent>
              </Card>
            </div>
          ) : null}
        </div>
      )}
    </div>
  );
}

type PaymentOutcome =
  | { kind: "none" }
  | { kind: "processing" }
  | { kind: "succeeded" }
  | { kind: "pending" }
  | { kind: "failed"; detail: string };

function initialPaymentOutcome(b: CreatePublicBookingResponse): PaymentOutcome {
  if (b.paymentState === "failed") {
    return {
      kind: "failed",
      detail: b.paymentFailureCode
        ? `The payment was declined (${b.paymentFailureCode}).`
        : "The payment was declined.",
    };
  }
  if (b.statusUrl && b.paymentState === "pending") return { kind: "processing" };
  if (b.operationId) return { kind: "succeeded" };
  return { kind: "none" };
}

function PaymentOutcomeNotice({ outcome }: { outcome: PaymentOutcome }) {
  if (outcome.kind === "none") return null;
  const styles: Record<Exclude<PaymentOutcome["kind"], "none">, string> = {
    processing: "border-sky-200 bg-sky-50 text-sky-900",
    succeeded: "border-emerald-200 bg-emerald-50 text-emerald-900",
    pending: "border-amber-200 bg-amber-50 text-amber-900",
    failed: "border-red-200 bg-red-50 text-red-900",
  };
  const text =
    outcome.kind === "processing"
      ? "Payment is being processed…"
      : outcome.kind === "succeeded"
        ? "Payment received."
        : outcome.kind === "pending"
          ? "Payment is still processing. Your reservation is confirmed; check its payment state later with Reservation Lookup."
          : `Payment not completed. ${outcome.detail} Your reservation is still confirmed and its balance remains outstanding; contact the hotel to arrange payment.`;
  return (
    <div
      role={outcome.kind === "failed" ? "alert" : "status"}
      aria-live="polite"
      data-testid="payment-outcome"
      data-outcome={outcome.kind}
      className={`rounded-lg border p-3 text-sm ${styles[outcome.kind]}`}
    >
      {text}
    </div>
  );
}
