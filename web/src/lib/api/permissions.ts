import type { SessionMeResponse } from "@/lib/api/types";

/**
 * Permission checks are encoded independently of role names per the architecture plan.
 */
export const PERMISSIONS = {
  TENANT_SETTINGS_READ: "tenant.settings.read",
  TENANT_SETTINGS_WRITE: "tenant.settings.write",
  STAFF_READ: "staff.read",
  STAFF_WRITE: "staff.write",
  PROPERTIES_ALL: "properties.all",
  PROPERTY_WRITE: "property.write",
  ROOMS_READ: "rooms.read",
  ROOMS_WRITE: "rooms.write",
  ROOMS_STATUS_WRITE: "rooms.status.write",
  RESERVATIONS_READ: "reservations.read",
  RESERVATIONS_WRITE: "reservations.write",
  RESERVATIONS_CHECKIN: "reservations.checkin",
  RESERVATIONS_POLICY_OVERRIDE: "reservations.policy_override",
  GUESTS_READ: "guests.read",
  GUESTS_WRITE: "guests.write",
  INVENTORY_READ: "inventory.read",
  INVENTORY_WRITE: "inventory.write",
  BILLING_READ: "billing.read",
  BILLING_COLLECT: "billing.collect",
  BILLING_REFUND: "billing.refund",
  REPORTS_READ: "reports.read",
  REPORTS_FINANCIAL: "reports.financial",
  POLICIES_READ: "policies.read",
  POLICIES_WRITE: "policies.write",
  POLICIES_PUBLISH: "policies.publish",
  PLATFORM_ADMIN: "platform.admin",
} as const;

export type Permission = (typeof PERMISSIONS)[keyof typeof PERMISSIONS];

export function hasPermission(
  session: SessionMeResponse | null | undefined,
  permission: string,
): boolean {
  if (!session) return false;
  if (session.permissions.includes("*")) return true;
  return session.permissions.includes(permission);
}

export function hasAnyPermission(
  session: SessionMeResponse | null | undefined,
  permissions: readonly string[],
): boolean {
  if (!session) return false;
  if (session.permissions.includes("*")) return true;
  return permissions.some((p) => session.permissions.includes(p));
}
