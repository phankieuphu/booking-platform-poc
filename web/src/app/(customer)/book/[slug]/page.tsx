"use client";

import React, { Suspense } from "react";
import { useParams, useSearchParams } from "next/navigation";
import { CustomerBookingExperience } from "@/components/customer/booking-experience";
import { LoadingState } from "@/components/shared/state-views";

function PropertyBookingPageContent() {
  const params = useParams<{ slug: string }>();
  const searchParams = useSearchParams();

  return (
    <CustomerBookingExperience
      slug={params.slug}
      initialArrival={searchParams.get("arrival") ?? undefined}
      initialDeparture={searchParams.get("departure") ?? undefined}
      initialAdults={Number(searchParams.get("adults") ?? "2") || 2}
      initialChildren={Number(searchParams.get("children") ?? "0") || 0}
    />
  );
}

export default function PropertyBookingPage() {
  return (
    <Suspense fallback={<LoadingState label="Loading booking portal…" />}>
      <PropertyBookingPageContent />
    </Suspense>
  );
}
