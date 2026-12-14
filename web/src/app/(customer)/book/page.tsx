"use client";

import React, { useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { FormField } from "@/components/shared/form-field";

export default function BookLandingPage() {
  const router = useRouter();
  const [slug, setSlug] = useState("");

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <div className="space-y-2">
        <h1 className="text-3xl font-bold tracking-tight">Direct Hotel Booking</h1>
        <p className="text-muted-foreground">
          Enter a published hotel slug to inspect rooms, live availability, and book with timed inventory holds.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Open a Property Booking Page</CardTitle>
          <CardDescription>
            Published hotels are accessible at <span className="font-mono">/book/&lt;property-slug&gt;</span>.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-col gap-3 sm:flex-row sm:items-end"
            onSubmit={(e) => {
              e.preventDefault();
              const clean = slug.trim().toLowerCase();
              if (clean) router.push(`/book/${encodeURIComponent(clean)}`);
            }}
          >
            <FormField
              id="hotel-slug"
              label="Property slug"
              required
              className="flex-1"
            >
              <Input
                id="hotel-slug"
                required
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
                placeholder="e.g. grand-harbor"
              />
            </FormField>
            <Button type="submit">
              <Search className="h-4 w-4" aria-hidden="true" />
              View Hotel
            </Button>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-5">
          <div>
            <p className="text-sm font-semibold">Already have a booking reference?</p>
            <p className="text-xs text-muted-foreground">
              Verify stay dates, room summary, and payment status using your confirmation reference and email.
            </p>
          </div>
          <Button asChild variant="outline">
            <Link href="/lookup">Look Up Reservation</Link>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
