import Link from "next/link";
import { Building2, Compass, ShieldCheck, ArrowRight } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";

export default function HomePage() {
  return (
    <div className="min-h-screen bg-background">
      <header className="border-b border-border bg-card">
        <div className="mx-auto flex h-16 max-w-6xl items-center justify-between px-4 sm:px-6">
          <div className="flex items-center gap-2.5">
            <span className="flex h-8 w-8 items-center justify-center rounded-md bg-primary text-xs font-bold text-primary-foreground">
              SG
            </span>
            <span className="text-base font-bold tracking-tight text-foreground">
              StayGrid Hospitality SaaS
            </span>
          </div>
          <nav aria-label="Quick portal links" className="flex items-center gap-2">
            <Button asChild variant="ghost" size="sm">
              <Link href="/lookup">Reservation Lookup</Link>
            </Button>
            <Button asChild size="sm">
              <Link href="/hotel/sign-in">Staff Sign In</Link>
            </Button>
          </nav>
        </div>
      </header>

      <main id="main-content" className="mx-auto max-w-6xl px-4 py-12 sm:px-6 sm:py-16">
        <div className="max-w-2xl space-y-4">
          <p className="text-xs font-semibold uppercase tracking-widest text-primary">
            Multi-Tenant Hotel Management &amp; Booking Platform
          </p>
          <h1 className="text-3xl font-bold tracking-tight text-foreground sm:text-4xl">
            Three portals, one source of truth for inventory, stays, stock, and billing.
          </h1>
          <p className="text-base text-muted-foreground">
            Choose a portal below to manage platform tenants, run day-to-day hotel
            operations, or search live room availability and book directly.
          </p>
        </div>

        <div className="mt-10 grid gap-6 md:grid-cols-3">
          <Card className="flex flex-col justify-between">
            <CardHeader>
              <div className="mb-2 flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <ShieldCheck className="h-5 w-5" aria-hidden="true" />
              </div>
              <CardTitle>Platform Administration</CardTitle>
              <CardDescription>
                Audited platform console for tenant directory, property overview,
                platform settings, and system audit history.
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-2">
              <Button asChild>
                <Link href="/platform/sign-in">
                  Open Platform Portal
                  <ArrowRight className="h-4 w-4" aria-hidden="true" />
                </Link>
              </Button>
            </CardContent>
          </Card>

          <Card className="flex flex-col justify-between">
            <CardHeader>
              <div className="mb-2 flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <Building2 className="h-5 w-5" aria-hidden="true" />
              </div>
              <CardTitle>Hotel Management</CardTitle>
              <CardDescription>
                Property switcher, calendars, front-desk workflows, staff and
                permissions, material inventory, folios, invoicing, and revenue reports.
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-2">
              <Button asChild>
                <Link href="/hotel/sign-in">
                  Hotel Staff Sign In
                  <ArrowRight className="h-4 w-4" aria-hidden="true" />
                </Link>
              </Button>
              <Button asChild variant="outline">
                <Link href="/hotel/register">Register New Business</Link>
              </Button>
            </CardContent>
          </Card>

          <Card className="flex flex-col justify-between">
            <CardHeader>
              <div className="mb-2 flex h-10 w-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <Compass className="h-5 w-5" aria-hidden="true" />
              </div>
              <CardTitle>Customer Booking</CardTitle>
              <CardDescription>
                Direct hotel booking with live room-type availability, timed
                inventory holds, simulated checkout, and reservation lookup.
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-2">
              <Button asChild>
                <Link href="/book">
                  Book a Stay
                  <ArrowRight className="h-4 w-4" aria-hidden="true" />
                </Link>
              </Button>
              <Button asChild variant="outline">
                <Link href="/lookup">Look Up Reservation</Link>
              </Button>
            </CardContent>
          </Card>
        </div>
      </main>
    </div>
  );
}
