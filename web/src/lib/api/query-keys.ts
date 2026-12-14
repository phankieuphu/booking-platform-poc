import type { UUID } from "@/lib/api/types";

/**
 * Structured TanStack Query keys.
 * Every authenticated query includes tenantId and (when property-scoped) propertyId,
 * plus explicit filters and pagination cursor to prevent cross-tenant or cross-property leaks.
 */
export const queryKeys = {
  me: () => ["auth", "me"] as const,

  platform: {
    all: () => ["platform"] as const,
    tenants: (filters: Record<string, unknown>) =>
      ["platform", "tenants", filters] as const,
    tenantDetail: (tenantId: UUID) =>
      ["platform", "tenants", tenantId] as const,
    properties: (filters: Record<string, unknown>) =>
      ["platform", "properties", filters] as const,
    auditEvents: (filters: Record<string, unknown>) =>
      ["platform", "audit-events", filters] as const,
    settings: () => ["platform", "settings"] as const,
  },

  tenant: {
    all: (tenantId: UUID | null) => ["tenant", tenantId] as const,
    settings: (tenantId: UUID | null) =>
      ["tenant", tenantId, "settings"] as const,
    staff: (tenantId: UUID | null, filters: Record<string, unknown>) =>
      ["tenant", tenantId, "staff", filters] as const,
    roles: (tenantId: UUID | null) => ["tenant", tenantId, "roles"] as const,
    properties: (tenantId: UUID | null) =>
      ["tenant", tenantId, "properties"] as const,
  },

  property: {
    all: (tenantId: UUID | null, propertyId: UUID | null) =>
      ["tenant", tenantId, "property", propertyId] as const,
    buildings: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "buildings"] as const,
    floors: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "floors"] as const,
    roomTypes: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "room-types"] as const,
    rooms: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "rooms"] as const,
    ratePlans: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "rate-plans"] as const,
    seasonalRules: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "seasonal-rules"] as const,
    calendar: (
      tenantId: UUID | null,
      propertyId: UUID,
      range: { from: string; to: string },
    ) => ["tenant", tenantId, "property", propertyId, "calendar", range] as const,
    reservations: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) =>
      ["tenant", tenantId, "property", propertyId, "reservations", filters] as const,
    reservationDetail: (
      tenantId: UUID | null,
      propertyId: UUID,
      reservationId: UUID,
    ) =>
      [
        "tenant",
        tenantId,
        "property",
        propertyId,
        "reservations",
        reservationId,
      ] as const,
    reservationPolicyAssessment: (
      tenantId: UUID | null,
      propertyId: UUID,
      reservationId: UUID,
      action: "cancel" | "no_show",
    ) =>
      [
        "tenant",
        tenantId,
        "property",
        propertyId,
        "reservations",
        reservationId,
        "policy-assessment",
        action,
      ] as const,
    policiesOverview: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "policies", "overview"] as const,
    policiesHistory: (
      tenantId: UUID | null,
      propertyId: UUID,
      params: Record<string, unknown>,
    ) =>
      [
        "tenant",
        tenantId,
        "property",
        propertyId,
        "policies",
        "history",
        params,
      ] as const,
    policyVersion: (
      tenantId: UUID | null,
      propertyId: UUID,
      versionId: UUID,
    ) =>
      [
        "tenant",
        tenantId,
        "property",
        propertyId,
        "policies",
        "versions",
        versionId,
      ] as const,
    guests: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) => ["tenant", tenantId, "property", propertyId, "guests", filters] as const,
    materials: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) => ["tenant", tenantId, "property", propertyId, "materials", filters] as const,
    suppliers: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "suppliers"] as const,
    storageLocations: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "storage-locations"] as const,
    departments: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "departments"] as const,
    stockBalances: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) =>
      ["tenant", tenantId, "property", propertyId, "stock-balances", filters] as const,
    stockMovements: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) =>
      [
        "tenant",
        tenantId,
        "property",
        propertyId,
        "stock-movements",
        filters,
      ] as const,
    lowStockAlerts: (tenantId: UUID | null, propertyId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "low-stock-alerts"] as const,
    folios: (
      tenantId: UUID | null,
      propertyId: UUID,
      filters: Record<string, unknown>,
    ) => ["tenant", tenantId, "property", propertyId, "folios", filters] as const,
    folioDetail: (tenantId: UUID | null, propertyId: UUID, folioId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "folios", folioId] as const,
    invoiceDetail: (tenantId: UUID | null, propertyId: UUID, invoiceId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "invoices", invoiceId] as const,
    receiptDetail: (tenantId: UUID | null, propertyId: UUID, receiptId: UUID) =>
      ["tenant", tenantId, "property", propertyId, "receipts", receiptId] as const,
    reports: (
      tenantId: UUID | null,
      propertyId: UUID,
      params: Record<string, unknown>,
    ) => ["tenant", tenantId, "property", propertyId, "reports", params] as const,
  },

  publicBooking: {
    property: (slug: string) => ["public", "property", slug] as const,
    availability: (slug: string, params: Record<string, unknown>) =>
      ["public", "property", slug, "availability", params] as const,
  },
};
