"use client";

import React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  BarChart3,
  BedDouble,
  CalendarDays,
  ClipboardList,
  Hotel,
  LayoutDashboard,
  Package,
  Receipt,
  Settings,
  ShieldAlert,
  Users,
  UserSquare2,
} from "lucide-react";
import { PortalShell, type PortalNavItem } from "@/components/shared/portal-shell";
import { EmptyState, LoadingState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { SelectInput } from "@/components/ui/input";
import { hasAnyPermission, PERMISSIONS } from "@/lib/api/permissions";
import { useSession } from "@/lib/auth/session-context";

const PUBLIC_HOTEL_PATHS = new Set(["/hotel/sign-in", "/hotel/register"]);

export default function HotelLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  const router = useRouter();
  const {
    session,
    isLoading,
    activeProperty,
    activePropertyId,
    setActivePropertyId,
    signOut,
  } = useSession();

  if (PUBLIC_HOTEL_PATHS.has(pathname)) {
    return <>{children}</>;
  }

  if (isLoading) {
    return (
      <div className="mx-auto max-w-lg p-8">
        <LoadingState label="Loading hotel workspace…" />
      </div>
    );
  }

  if (!session || !session.tenantId) {
    return (
      <main id="main-content" className="mx-auto max-w-lg p-8">
        <EmptyState
          icon={<ShieldAlert className="h-5 w-5" />}
          title="Hotel staff sign-in required"
          description="Sign in with your tenant account or register a new hospitality business to access the hotel management portal."
          action={
            <div className="flex flex-wrap justify-center gap-2">
              <Button asChild>
                <Link href="/hotel/sign-in">Sign in</Link>
              </Button>
              <Button asChild variant="outline">
                <Link href="/hotel/register">Register business</Link>
              </Button>
            </div>
          }
        />
      </main>
    );
  }

  const navItems: PortalNavItem[] = [
    {
      href: "/hotel/dashboard",
      label: "Dashboard",
      icon: <LayoutDashboard className="h-4 w-4" />,
    },
    ...(hasAnyPermission(session, [
      PERMISSIONS.ROOMS_READ,
      PERMISSIONS.ROOMS_STATUS_WRITE,
      PERMISSIONS.RESERVATIONS_READ,
    ])
      ? [
          {
            href: "/hotel/calendar",
            label: "Room Calendar",
            icon: <CalendarDays className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.RESERVATIONS_READ,
      PERMISSIONS.RESERVATIONS_WRITE,
      PERMISSIONS.RESERVATIONS_CHECKIN,
    ])
      ? [
          {
            href: "/hotel/reservations",
            label: "Reservations",
            icon: <ClipboardList className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.GUESTS_READ,
      PERMISSIONS.GUESTS_WRITE,
    ])
      ? [
          {
            href: "/hotel/guests",
            label: "Guests",
            icon: <UserSquare2 className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.ROOMS_READ,
      PERMISSIONS.ROOMS_WRITE,
      PERMISSIONS.ROOMS_STATUS_WRITE,
      PERMISSIONS.PROPERTY_WRITE,
      PERMISSIONS.POLICIES_READ,
      PERMISSIONS.POLICIES_WRITE,
      PERMISSIONS.POLICIES_PUBLISH,
    ])
      ? [
          {
            href: "/hotel/properties",
            label: "Properties & Rooms",
            icon: <BedDouble className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.INVENTORY_READ,
      PERMISSIONS.INVENTORY_WRITE,
    ])
      ? [
          {
            href: "/hotel/inventory",
            label: "Stock & Suppliers",
            icon: <Package className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.BILLING_READ,
      PERMISSIONS.BILLING_COLLECT,
      PERMISSIONS.BILLING_REFUND,
    ])
      ? [
          {
            href: "/hotel/billing",
            label: "Folios & Billing",
            icon: <Receipt className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [PERMISSIONS.REPORTS_READ])
      ? [
          {
            href: "/hotel/reports",
            label: "Reports",
            icon: <BarChart3 className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.STAFF_READ,
      PERMISSIONS.STAFF_WRITE,
    ])
      ? [
          {
            href: "/hotel/staff",
            label: "Staff & Permissions",
            icon: <Users className="h-4 w-4" />,
          },
        ]
      : []),
    ...(hasAnyPermission(session, [
      PERMISSIONS.TENANT_SETTINGS_READ,
      PERMISSIONS.TENANT_SETTINGS_WRITE,
    ])
      ? [
          {
            href: "/hotel/settings",
            label: "Branding & Settings",
            icon: <Settings className="h-4 w-4" />,
          },
        ]
      : []),
  ];

  // Fallback so a newly authenticated user with minimal or custom permissions always sees core nav
  const visibleNav =
    navItems.length > 1
      ? navItems
      : [
          ...navItems,
          {
            href: "/hotel/calendar",
            label: "Room Calendar",
            icon: <CalendarDays className="h-4 w-4" />,
          },
          {
            href: "/hotel/reservations",
            label: "Reservations",
            icon: <ClipboardList className="h-4 w-4" />,
          },
          {
            href: "/hotel/properties",
            label: "Properties & Rooms",
            icon: <BedDouble className="h-4 w-4" />,
          },
        ];

  const headerExtra = (
    <div className="flex flex-wrap items-center gap-3">
      {session.assignedProperties.length > 0 ? (
        <div className="flex items-center gap-2">
          <Hotel className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
          <label htmlFor="property-switcher" className="sr-only">
            Active property
          </label>
          <SelectInput
            id="property-switcher"
            aria-label="Active property"
            className="h-8 w-52 text-xs font-medium"
            value={activePropertyId ?? ""}
            onChange={(e) => setActivePropertyId(e.target.value)}
          >
            {session.assignedProperties.map((p) => (
              <option key={p.propertyId} value={p.propertyId}>
                {p.name} ({p.currency})
              </option>
            ))}
          </SelectInput>
        </div>
      ) : (
        <Button asChild size="sm" variant="outline">
          <Link href="/hotel/properties">Create first property</Link>
        </Button>
      )}
      {activeProperty?.slug && (
        <Button asChild variant="ghost" size="sm" className="hidden sm:inline-flex">
          <Link href={`/book/${activeProperty.slug}`}>Public Booking Page</Link>
        </Button>
      )}
    </div>
  );

  return (
    <PortalShell
      portalName={session.tenantName ?? "Hotel Portal"}
      portalBadge={activeProperty ? `${activeProperty.timeZone}` : "Hotel Operations"}
      navItems={visibleNav}
      headerExtra={headerExtra}
      userName={session.fullName}
      userEmail={session.email}
      onSignOut={async () => {
        await signOut();
        router.push("/hotel/sign-in");
      }}
    >
      {children}
    </PortalShell>
  );
}
