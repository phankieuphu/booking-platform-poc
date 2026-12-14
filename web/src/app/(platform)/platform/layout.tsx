"use client";

import React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  Activity,
  Building,
  Building2,
  Settings,
  ShieldAlert,
} from "lucide-react";
import { PortalShell } from "@/components/shared/portal-shell";
import { EmptyState, LoadingState } from "@/components/shared/state-views";
import { Button } from "@/components/ui/button";
import { useSession } from "@/lib/auth/session-context";

const PLATFORM_NAV = [
  {
    href: "/platform/tenants",
    label: "Tenants",
    icon: <Building2 className="h-4 w-4" />,
  },
  {
    href: "/platform/properties",
    label: "Properties",
    icon: <Building className="h-4 w-4" />,
  },
  {
    href: "/platform/audit",
    label: "Audit & Activity",
    icon: <Activity className="h-4 w-4" />,
  },
  {
    href: "/platform/settings",
    label: "Platform Settings",
    icon: <Settings className="h-4 w-4" />,
  },
];

export default function PlatformLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  const router = useRouter();
  const { session, isLoading, signOut } = useSession();

  if (pathname === "/platform/sign-in") {
    return <>{children}</>;
  }

  if (isLoading) {
    return (
      <div className="mx-auto max-w-lg p-8">
        <LoadingState label="Verifying platform administrator session…" />
      </div>
    );
  }

  if (!session || !session.isPlatformAdmin) {
    return (
      <main id="main-content" className="mx-auto max-w-lg p-8">
        <EmptyState
          icon={<ShieldAlert className="h-5 w-5" />}
          title="Platform administrator access required"
          description="Sign in with a platform administrator account to inspect tenants, properties, system settings, and audit logs."
          action={
            <div className="flex flex-wrap justify-center gap-2">
              <Button asChild>
                <Link href="/platform/sign-in">Sign in to Platform Portal</Link>
              </Button>
              <Button asChild variant="outline">
                <Link href="/">Back to portals</Link>
              </Button>
            </div>
          }
        />
      </main>
    );
  }

  return (
    <PortalShell
      portalName="StayGrid Platform"
      portalBadge="Platform Admin"
      navItems={PLATFORM_NAV}
      userName={session.fullName}
      userEmail={session.email}
      onSignOut={async () => {
        await signOut();
        router.push("/platform/sign-in");
      }}
    >
      {children}
    </PortalShell>
  );
}
