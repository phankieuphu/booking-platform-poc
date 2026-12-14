"use client";

import React, { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useMutation } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api } from "@/lib/api/client";
import { takeLookupPrefill } from "@/lib/lookup-prefill";
import { isApiError } from "@/lib/api/problem";
import { formatBusinessDate, formatMoney } from "@/lib/format";
import { FormField } from "@/components/shared/form-field";
import { StatusBadge } from "@/components/shared/status-badge";
import { ErrorBanner, LoadingState } from "@/components/shared/state-views";
import { AgreedTermsSummary } from "@/components/customer/policy-terms-card";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";

function ReservationLookupContent() {
  // The reference and email are handed over in sessionStorage, never in the URL, so they stay out
  // of browser history, referrers, and URL-based telemetry.
  const [bookingReference, setBookingReference] = useState("");
  const [email, setEmail] = useState("");
  const prefillRead = useRef(false);

  const lookupMutation = useMutation({
    mutationFn: () =>
      api.lookupPublicReservation({
        bookingReference: bookingReference.trim().toUpperCase(),
        email: email.trim(),
      }),
  });

  useEffect(() => {
    if (prefillRead.current) return;
    prefillRead.current = true;
    const prefill = takeLookupPrefill();
    if (prefill) {
      setBookingReference(prefill.bookingReference);
      setEmail(prefill.email);
    }
  }, []);

  const fieldErrors = isApiError(lookupMutation.error)
    ? lookupMutation.error.fieldErrors
    : {};

  return (
    <div className="mx-auto max-w-xl space-y-6">
      <div className="space-y-1">
        <h1 className="text-3xl font-bold tracking-tight">
          Reservation Lookup
        </h1>
        <p className="text-sm text-muted-foreground">
          Enter your booking reference and the guest email address used during checkout.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Find Your Booking</CardTitle>
          <CardDescription>
            Protected by rate limiting and exact reference + email verification.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              lookupMutation.mutate();
            }}
          >
            {lookupMutation.error && <ErrorBanner error={lookupMutation.error} />}
            <FormField
              id="lookup-ref"
              label="Booking reference"
              required
              error={fieldErrors.bookingReference}
            >
              <Input
                id="lookup-ref"
                required
                className="font-mono uppercase"
                value={bookingReference}
                onChange={(e) => setBookingReference(e.target.value)}
                hasError={Boolean(fieldErrors.bookingReference)}
                placeholder="e.g. BK-9F4K2M8X"
              />
            </FormField>
            <FormField
              id="lookup-email"
              label="Guest email"
              required
              error={fieldErrors.email}
            >
              <Input
                id="lookup-email"
                type="email"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                hasError={Boolean(fieldErrors.email)}
                placeholder="guest@example.com"
              />
            </FormField>
            <Button
              type="submit"
              className="w-full"
              disabled={lookupMutation.isPending}
            >
              <Search className="h-4 w-4" aria-hidden="true" />
              {lookupMutation.isPending
                ? "Searching reservation…"
                : "Look Up Reservation"}
            </Button>
          </form>
        </CardContent>
      </Card>

      {lookupMutation.data && (
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <CardTitle className="font-mono">
                  {lookupMutation.data.bookingReference}
                </CardTitle>
                <CardDescription>
                  {lookupMutation.data.propertyName} ·{" "}
                  {lookupMutation.data.guestName}
                </CardDescription>
              </div>
              <div className="flex gap-1.5">
                <StatusBadge status={lookupMutation.data.reservationState} />
                <StatusBadge status={lookupMutation.data.paymentState} />
              </div>
            </div>
          </CardHeader>
          <CardContent className="space-y-4 text-sm">
            <dl className="grid gap-3 rounded-lg border border-border bg-secondary/30 p-4 sm:grid-cols-2">
              <div>
                <dt className="text-xs text-muted-foreground">Check-in</dt>
                <dd className="font-medium">
                  {formatBusinessDate(lookupMutation.data.arrival)}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Check-out</dt>
                <dd className="font-medium">
                  {formatBusinessDate(lookupMutation.data.departure)}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Confirmed Total</dt>
                <dd className="font-semibold">
                  {formatMoney(lookupMutation.data.confirmedTotal)}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Balance Due</dt>
                <dd className="font-semibold">
                  {formatMoney(lookupMutation.data.balanceDue)}
                </dd>
              </div>
              {lookupMutation.data.taxTotal && (
                <div className="sm:col-span-2">
                  <dt className="text-xs text-muted-foreground">Taxes Included / Itemized</dt>
                  <dd className="font-medium">
                    {formatMoney(lookupMutation.data.taxTotal)}
                  </dd>
                </div>
              )}
            </dl>

            <div>
              <h2 className="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                Rooms Reserved
              </h2>
              <ul className="space-y-1">
                {lookupMutation.data.roomSummary.map((r, idx) => (
                  <li key={idx} className="flex justify-between">
                    <span>{r.roomTypeName}</span>
                    <span className="font-medium">× {r.quantity}</span>
                  </li>
                ))}
              </ul>
            </div>

            <AgreedTermsSummary
              terms={lookupMutation.data.agreedTerms}
              currency={lookupMutation.data.confirmedTotal.currency}
              heading="Agreed Cancellation & No-Show Terms"
              compact
            />

            <Button asChild variant="outline" size="sm">
              <Link href={`/book/${lookupMutation.data.propertySlug}`}>
                View hotel page
              </Link>
            </Button>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

export default function ReservationLookupPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading reservation lookup…" />}>
      <ReservationLookupContent />
    </Suspense>
  );
}
