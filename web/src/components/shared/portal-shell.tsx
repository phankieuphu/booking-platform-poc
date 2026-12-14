"use client";

import React, { useState } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { LogOut, Menu, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export interface PortalNavItem {
  href: string;
  label: string;
  icon: React.ReactNode;
  matchExact?: boolean;
}

export function PortalShell({
  portalName,
  portalBadge,
  navItems,
  headerExtra,
  userEmail,
  userName,
  onSignOut,
  children,
}: {
  portalName: string;
  portalBadge: string;
  navItems: PortalNavItem[];
  headerExtra?: React.ReactNode;
  userEmail?: string;
  userName?: string;
  onSignOut?: () => void;
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  const isActive = (item: PortalNavItem) => {
    if (item.matchExact) return pathname === item.href;
    return pathname === item.href || pathname.startsWith(`${item.href}/`);
  };

  const navList = (
    <nav aria-label={`${portalName} navigation`} className="space-y-1 p-3">
      {navItems.map((item) => {
        const active = isActive(item);
        return (
          <Link
            key={item.href}
            href={item.href}
            onClick={() => setMobileMenuOpen(false)}
            aria-current={active ? "page" : undefined}
            className={cn(
              "flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              active
                ? "bg-primary text-primary-foreground shadow-2xs"
                : "text-muted-foreground hover:bg-secondary hover:text-foreground",
            )}
          >
            <span className="shrink-0" aria-hidden="true">
              {item.icon}
            </span>
            <span className="truncate">{item.label}</span>
          </Link>
        );
      })}
    </nav>
  );

  return (
    <div className="flex min-h-screen flex-col bg-background lg:flex-row">
      {/* Desktop Sidebar */}
      <aside className="hidden w-64 shrink-0 flex-col border-r border-border bg-card lg:flex">
        <div className="flex h-16 items-center justify-between border-b border-border px-4">
          <Link
            href="/"
            className="flex items-center gap-2 font-bold tracking-tight text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-sm"
          >
            <span className="flex h-8 w-8 items-center justify-center rounded-md bg-primary text-xs font-bold text-primary-foreground">
              SG
            </span>
            <div className="leading-tight">
              <div className="text-sm font-bold">{portalName}</div>
              <div className="text-[11px] font-medium text-muted-foreground">
                {portalBadge}
              </div>
            </div>
          </Link>
        </div>

        <div className="flex-1 overflow-y-auto">{navList}</div>

        {(userEmail || onSignOut) && (
          <div className="border-t border-border p-3">
            <div className="mb-2 px-2">
              {userName && (
                <p className="truncate text-sm font-medium text-foreground">
                  {userName}
                </p>
              )}
              {userEmail && (
                <p className="truncate text-xs text-muted-foreground">
                  {userEmail}
                </p>
              )}
            </div>
            {onSignOut && (
              <Button
                variant="outline"
                size="sm"
                className="w-full justify-start"
                onClick={onSignOut}
              >
                <LogOut className="h-4 w-4" aria-hidden="true" />
                Sign out
              </Button>
            )}
          </div>
        )}
      </aside>

      {/* Main Column */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-16 items-center justify-between gap-3 border-b border-border bg-card/95 px-4 backdrop-blur-xs lg:px-6">
          <div className="flex items-center gap-2 lg:hidden">
            <Button
              variant="ghost"
              size="icon"
              aria-label={mobileMenuOpen ? "Close navigation menu" : "Open navigation menu"}
              aria-expanded={mobileMenuOpen}
              onClick={() => setMobileMenuOpen((v) => !v)}
            >
              {mobileMenuOpen ? (
                <X className="h-5 w-5" />
              ) : (
                <Menu className="h-5 w-5" />
              )}
            </Button>
            <span className="text-sm font-bold text-foreground">{portalName}</span>
          </div>

          <div className="flex flex-1 items-center justify-end gap-3">
            {headerExtra}
          </div>
        </header>

        {/* Mobile Drawer */}
        {mobileMenuOpen && (
          <div className="border-b border-border bg-card lg:hidden">
            {navList}
            {onSignOut && (
              <div className="border-t border-border p-3">
                <Button
                  variant="outline"
                  size="sm"
                  className="w-full justify-start"
                  onClick={onSignOut}
                >
                  <LogOut className="h-4 w-4" aria-hidden="true" />
                  Sign out
                </Button>
              </div>
            )}
          </div>
        )}

        <main id="main-content" className="flex-1 p-4 lg:p-6">
          <div className="mx-auto max-w-7xl space-y-6">{children}</div>
        </main>
      </div>
    </div>
  );
}
