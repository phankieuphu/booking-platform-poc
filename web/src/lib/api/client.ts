import { ApiError } from "@/lib/api/problem";
import type {
  AsyncOperationResponse,
  AuditEvent,
  Building,
  BusinessDate,
  CreateHoldRequest,
  CreateHoldResponse,
  CreatePolicyDraftRequest,
  CreatePublicBookingRequest,
  CreatePublicBookingResponse,
  CreateSessionRequest,
  CreateStaffRequest,
  CreateStaffReservationRequest,
  CreateStockMovementRequest,
  CreateStockMovementResponse,
  Department,
  Floor,
  FolioDetail,
  FolioEntryKind,
  FolioSummary,
  GuestSummary,
  InvoiceDetail,
  LowStockAlert,
  MaterialItem,
  PaginatedResponse,
  PaymentRecord,
  PlatformPropertySummary,
  PlatformSettings,
  PlatformTenantDetail,
  PlatformTenantSummary,
  PolicyActivationRequest,
  PolicyAssessment,
  PolicyCommandRequest,
  PolicyHistoryItem,
  PolicyOverview,
  PolicyPreview,
  PolicyPreviewRequest,
  PolicyVersion,
  ProblemDetails,
  PropertyCalendarResponse,
  PropertyDetail,
  PropertyReportResponse,
  PublicAvailabilityResponse,
  PublicPropertyProfile,
  PublicReservationLookupResponse,
  PublishPolicyRequest,
  RatePlan,
  ReceiptDetail,
  RecordPaymentRequest,
  RecordRefundRequest,
  RefundRecord,
  RegisterBusinessRequest,
  RegisterBusinessResponse,
  ReportCalculationBasis,
  ReportGranularity,
  ReservationDetail,
  ReservationLookupRequest,
  ReservationSummary,
  RoleDefinition,
  Room,
  RoomOperationalStatus,
  RoomType,
  SeasonalRule,
  SessionMeResponse,
  StaffMember,
  StockBalance,
  StockMovement,
  StockMovementType,
  StorageLocation,
  Supplier,
  TenantSettings,
  UpdatePolicyDraftRequest,
  UpdateStaffRequest,
  UUID,
} from "@/lib/api/types";
import type { components } from "@/lib/api/openapi.generated";

// PATCH payloads come straight from the generated contract: null is not "clear" (the API ignores it).
type Schemas = components["schemas"];

const API_BASE = process.env.NEXT_PUBLIC_API_BASE_URL ?? "/api/v1";
const UNSAFE_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

function readCookie(name: string): string | null {
  if (typeof document === "undefined") return null;
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const match = document.cookie.match(new RegExp(`(?:^|; )${escaped}=([^;]*)`));
  return match ? decodeURIComponent(match[1]) : null;
}

function getCsrfToken(): string | null {
  return readCookie("csrf_token") ?? readCookie("XSRF-TOKEN");
}

function buildQuery(params?: Record<string, string | number | boolean | null | undefined>): string {
  if (!params) return "";
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") {
      sp.set(k, String(v));
    }
  }
  const str = sp.toString();
  return str ? `?${str}` : "";
}

export interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  idempotencyKey?: string;
  signal?: AbortSignal;
  headers?: Record<string, string>;
}

export interface RequestResult<T> {
  status: number;
  data: T;
}

export async function apiRequestWithMeta<T>(
  path: string,
  options: RequestOptions = {},
): Promise<RequestResult<T>> {
  const method = options.method ?? "GET";
  const url = path.startsWith("http") || path.startsWith("/api/")
    ? path
    : `${API_BASE}${path.startsWith("/") ? path : `/${path}`}`;

  const headers: Record<string, string> = {
    Accept: "application/json, application/problem+json",
    ...options.headers,
  };

  if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }

  if (options.idempotencyKey) {
    headers["Idempotency-Key"] = options.idempotencyKey;
  }

  if (UNSAFE_METHODS.has(method)) {
    const csrf = getCsrfToken();
    if (csrf) {
      headers["X-CSRF-Token"] = csrf;
    }
  }

  const response = await fetch(url, {
    method,
    headers,
    credentials: "include",
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    signal: options.signal,
  });

  if (response.status === 204) {
    return { status: 204, data: undefined as T };
  }

  const contentType = response.headers.get("content-type") ?? "";
  let parsed: unknown = null;
  if (
    contentType.includes("application/json") ||
    contentType.includes("application/problem+json")
  ) {
    parsed = await response.json().catch(() => null);
  } else {
    const text = await response.text().catch(() => "");
    parsed = text ? { detail: text } : null;
  }

  if (!response.ok) {
    const problem: ProblemDetails =
      parsed && typeof parsed === "object"
        ? {
            ...(parsed as Record<string, unknown>),
            status:
              typeof (parsed as ProblemDetails).status === "number"
                ? (parsed as ProblemDetails).status
                : response.status,
            code:
              typeof (parsed as ProblemDetails).code === "string"
                ? (parsed as ProblemDetails).code
                : `HTTP_${response.status}`,
            detail:
              typeof (parsed as ProblemDetails).detail === "string"
                ? (parsed as ProblemDetails).detail
                : response.statusText || "Request failed",
            title: (parsed as ProblemDetails).title,
            type: (parsed as ProblemDetails).type,
            requestId:
              (parsed as ProblemDetails).requestId ??
              response.headers.get("x-request-id") ??
              undefined,
            fieldErrors: (parsed as ProblemDetails).fieldErrors,
          }
        : {
            status: response.status,
            code: `HTTP_${response.status}`,
            detail: response.statusText || "Request failed",
            requestId: response.headers.get("x-request-id") ?? undefined,
          };
    throw new ApiError(problem);
  }

  return { status: response.status, data: parsed as T };
}

export async function apiRequest<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const { data } = await apiRequestWithMeta<T>(path, options);
  return data;
}

export async function pollAsyncOperation(
  statusUrl: string,
  options?: { maxAttempts?: number; intervalMs?: number; signal?: AbortSignal },
): Promise<AsyncOperationResponse> {
  const maxAttempts = options?.maxAttempts ?? 12;
  const intervalMs = options?.intervalMs ?? 800;

  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    const res = await apiRequest<AsyncOperationResponse>(statusUrl, {
      signal: options?.signal,
    });
    if (res.status === "succeeded" || res.status === "failed") {
      return res;
    }
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
  }

  return {
    operationId: "",
    statusUrl,
    status: "pending",
  };
}

// ============================================================================
// Domain API Functions strictly following /api/v1 OpenAPI contract
// ============================================================================

export const api = {
  // Identity & Sessions
  registerBusiness(payload: RegisterBusinessRequest) {
    return apiRequest<RegisterBusinessResponse>("/businesses", {
      method: "POST",
      body: payload,
    });
  },
  createSession(payload: CreateSessionRequest) {
    return apiRequest<SessionMeResponse>("/sessions", {
      method: "POST",
      body: payload,
    });
  },
  deleteSession() {
    return apiRequest<void>("/sessions/current", {
      method: "DELETE",
    });
  },
  getMe() {
    return apiRequest<SessionMeResponse>("/me");
  },

  // Platform Administration
  listPlatformTenants(params?: {
    q?: string;
    status?: "active" | "suspended";
    sort?: "name" | "-createdAt";
    cursor?: string;
    limit?: number;
  }) {
    return apiRequest<PaginatedResponse<PlatformTenantSummary>>(
      `/platform/tenants${buildQuery(params)}`,
    );
  },
  getPlatformTenant(tenantId: UUID) {
    return apiRequest<PlatformTenantDetail>(`/platform/tenants/${tenantId}`);
  },
  listPlatformProperties(params?: {
    tenantId?: UUID;
    q?: string;
    published?: "true" | "false";
    cursor?: string;
    limit?: number;
  }) {
    return apiRequest<PaginatedResponse<PlatformPropertySummary>>(
      `/platform/properties${buildQuery(params)}`,
    );
  },
  listPlatformAuditEvents(params?: {
    tenantId?: UUID;
    action?: string;
    actor?: string;
    from?: string;
    to?: string;
    cursor?: string;
    limit?: number;
  }) {
    return apiRequest<PaginatedResponse<AuditEvent>>(
      `/platform/audit-events${buildQuery(params)}`,
    );
  },
  getPlatformSettings() {
    return apiRequest<PlatformSettings>("/platform/settings");
  },
  updatePlatformSettings(payload: Schemas["PlatformSettingsUpdate"]) {
    return apiRequest<PlatformSettings>("/platform/settings", {
      method: "PATCH",
      body: payload,
    });
  },

  // Tenant Settings, Branding, Staff, Roles
  getTenantSettings() {
    return apiRequest<TenantSettings>("/tenant/settings");
  },
  updateTenantSettings(payload: Schemas["TenantSettingsUpdate"]) {
    return apiRequest<TenantSettings>("/tenant/settings", {
      method: "PATCH",
      body: payload,
    });
  },
  listStaff(params?: { q?: string; status?: "active" | "disabled" | "invited"; cursor?: string; limit?: number }) {
    return apiRequest<PaginatedResponse<StaffMember>>(
      `/tenant/staff${buildQuery(params)}`,
    );
  },
  createStaff(payload: CreateStaffRequest) {
    return apiRequest<StaffMember>("/tenant/staff", {
      method: "POST",
      body: payload,
    });
  },
  updateStaff(staffId: UUID, payload: UpdateStaffRequest) {
    return apiRequest<StaffMember>(`/tenant/staff/${staffId}`, {
      method: "PATCH",
      body: payload,
    });
  },
  listRoles() {
    return apiRequest<PaginatedResponse<RoleDefinition>>("/tenant/roles");
  },

  // Properties & Rooms
  listProperties() {
    return apiRequest<PaginatedResponse<PropertyDetail>>("/properties");
  },
  createProperty(payload: {
    name: string;
    slug: string;
    currency: string;
    timeZone: string;
    description?: string;
    address?: string;
    arrivalCutoffTime?: string;
    noShowCutoffTime?: string;
    holdDurationMinutes?: number;
    published?: boolean;
  }) {
    return apiRequest<PropertyDetail>("/properties", {
      method: "POST",
      body: payload,
    });
  },
  updateProperty(propertyId: UUID, payload: Partial<PropertyDetail>) {
    return apiRequest<PropertyDetail>(`/properties/${propertyId}`, {
      method: "PATCH",
      body: payload,
    });
  },
  listBuildings(propertyId: UUID) {
    return apiRequest<PaginatedResponse<Building>>(
      `/properties/${propertyId}/buildings`,
    );
  },
  createBuilding(propertyId: UUID, payload: { name: string; code: string }) {
    return apiRequest<Building>(`/properties/${propertyId}/buildings`, {
      method: "POST",
      body: payload,
    });
  },
  listFloors(propertyId: UUID) {
    return apiRequest<PaginatedResponse<Floor>>(
      `/properties/${propertyId}/floors`,
    );
  },
  createFloor(
    propertyId: UUID,
    payload: { buildingId: UUID; name: string; levelNumber: number },
  ) {
    return apiRequest<Floor>(`/properties/${propertyId}/floors`, {
      method: "POST",
      body: payload,
    });
  },
  listRoomTypes(propertyId: UUID) {
    return apiRequest<PaginatedResponse<RoomType>>(
      `/properties/${propertyId}/room-types`,
    );
  },
  createRoomType(
    propertyId: UUID,
    payload: {
      name: string;
      code: string;
      description?: string;
      maxOccupancy: number;
      baseRateMinor: number;
      currency: string;
      amenities?: string[];
    },
  ) {
    return apiRequest<RoomType>(`/properties/${propertyId}/room-types`, {
      method: "POST",
      body: payload,
    });
  },
  listRooms(propertyId: UUID) {
    return apiRequest<PaginatedResponse<Room>>(`/properties/${propertyId}/rooms`);
  },
  createRoom(
    propertyId: UUID,
    payload: {
      roomTypeId: UUID;
      roomNumber: string;
      buildingId?: UUID;
      floorId?: UUID;
      notes?: string;
    },
  ) {
    return apiRequest<Room>(`/properties/${propertyId}/rooms`, {
      method: "POST",
      body: payload,
    });
  },
  updateRoomStatus(
    propertyId: UUID,
    roomId: UUID,
    payload: {
      status: RoomOperationalStatus;
      startDate?: BusinessDate;
      endDate?: BusinessDate;
      reason?: string;
    },
  ) {
    return apiRequest<Room>(
      `/properties/${propertyId}/rooms/${roomId}/status`,
      {
        method: "POST",
        body: payload,
      },
    );
  },
  listRatePlans(propertyId: UUID) {
    return apiRequest<PaginatedResponse<RatePlan>>(
      `/properties/${propertyId}/rate-plans`,
    );
  },
  createRatePlan(
    propertyId: UUID,
    payload: {
      roomTypeId: UUID;
      name: string;
      code: string;
      nightlyRateMinor: number;
      currency: string;
      refundable: boolean;
    },
  ) {
    return apiRequest<RatePlan>(`/properties/${propertyId}/rate-plans`, {
      method: "POST",
      body: payload,
    });
  },
  listSeasonalRules(propertyId: UUID) {
    return apiRequest<PaginatedResponse<SeasonalRule>>(
      `/properties/${propertyId}/seasonal-rules`,
    );
  },
  createSeasonalRule(
    propertyId: UUID,
    payload: {
      name: string;
      roomTypeId?: UUID;
      ratePlanId?: UUID;
      startDate: BusinessDate;
      endDate: BusinessDate;
      adjustmentType: "fixed_minor" | "percentage";
      adjustmentValue: number;
    },
  ) {
    return apiRequest<SeasonalRule>(`/properties/${propertyId}/seasonal-rules`, {
      method: "POST",
      body: payload,
    });
  },
  getPropertyCalendar(propertyId: UUID, params: { from: BusinessDate; to: BusinessDate }) {
    return apiRequest<PropertyCalendarResponse>(
      `/properties/${propertyId}/calendar${buildQuery(params)}`,
    );
  },

  // Public Customer Booking
  getPublicProperty(slug: string) {
    return apiRequest<PublicPropertyProfile>(`/public/properties/${encodeURIComponent(slug)}`);
  },
  getPublicAvailability(
    slug: string,
    params: {
      arrival: BusinessDate;
      departure: BusinessDate;
      adults: number;
      children?: number;
    },
  ) {
    return apiRequest<PublicAvailabilityResponse>(
      `/public/properties/${encodeURIComponent(slug)}/availability${buildQuery(params)}`,
    );
  },
  createPublicHold(slug: string, payload: CreateHoldRequest) {
    return apiRequest<CreateHoldResponse>(
      `/public/properties/${encodeURIComponent(slug)}/holds`,
      {
        method: "POST",
        body: payload,
      },
    );
  },
  createPublicBooking(
    slug: string,
    payload: CreatePublicBookingRequest,
    idempotencyKey: string,
  ) {
    return apiRequestWithMeta<CreatePublicBookingResponse>(
      `/public/properties/${encodeURIComponent(slug)}/bookings`,
      {
        method: "POST",
        body: payload,
        idempotencyKey,
      },
    );
  },
  lookupPublicReservation(payload: ReservationLookupRequest) {
    return apiRequest<PublicReservationLookupResponse>(
      "/public/reservation-lookup",
      {
        method: "POST",
        body: payload,
      },
    );
  },

  // Staff Reservations & Guests
  listReservations(
    propertyId: UUID,
    params?: {
      q?: string;
      status?: string;
      arrivalFrom?: BusinessDate;
      arrivalTo?: BusinessDate;
      sort?: "arrival" | "-arrival" | "departure" | "-departure";
      cursor?: string;
      limit?: number;
    },
  ) {
    return apiRequest<PaginatedResponse<ReservationSummary>>(
      `/properties/${propertyId}/reservations${buildQuery(params)}`,
    );
  },
  getReservation(propertyId: UUID, reservationId: UUID) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}`,
    );
  },
  createStaffReservation(
    propertyId: UUID,
    payload: CreateStaffReservationRequest,
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations`,
      {
        method: "POST",
        body: payload,
      },
    );
  },
  updateReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload: {
      arrival?: BusinessDate;
      departure?: BusinessDate;
      specialRequests?: string;
      reprice?: boolean;
      applyCurrentPolicy?: boolean;
      reason?: string;
    },
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}`,
      {
        method: "PATCH",
        body: payload,
      },
    );
  },
  checkInReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload?: { roomId?: UUID; reason?: string },
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}/check-in`,
      { method: "POST", body: payload ?? {} },
    );
  },
  transferReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload: {
      fromRoomId: UUID;
      toRoomId: UUID;
      effectiveDate?: BusinessDate;
      reprice?: boolean;
      reason: string;
    },
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}/transfer`,
      { method: "POST", body: payload },
    );
  },
  checkOutReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload?: { reason?: string },
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}/check-out`,
      { method: "POST", body: payload ?? {} },
    );
  },
  cancelReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload: PolicyCommandRequest,
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}/cancel`,
      { method: "POST", body: payload },
    );
  },
  markNoShowReservation(
    propertyId: UUID,
    reservationId: UUID,
    payload: PolicyCommandRequest,
  ) {
    return apiRequest<ReservationDetail>(
      `/properties/${propertyId}/reservations/${reservationId}/no-show`,
      { method: "POST", body: payload },
    );
  },
  getReservationPolicyAssessment(
    propertyId: UUID,
    reservationId: UUID,
    params: { action: "cancel" | "no_show" },
  ) {
    return apiRequest<PolicyAssessment>(
      `/properties/${propertyId}/reservations/${reservationId}/policy-assessment${buildQuery(params)}`,
    );
  },

  // Property Operating Policies
  getPolicyOverview(propertyId: UUID) {
    return apiRequest<PolicyOverview>(`/properties/${propertyId}/policies`);
  },
  listPolicyHistory(
    propertyId: UUID,
    params?: { cursor?: string; limit?: number },
  ) {
    return apiRequest<PaginatedResponse<PolicyHistoryItem>>(
      `/properties/${propertyId}/policies/history${buildQuery(params)}`,
    );
  },
  getPolicyVersion(propertyId: UUID, versionId: UUID) {
    return apiRequest<PolicyVersion>(
      `/properties/${propertyId}/policies/versions/${versionId}`,
    );
  },
  createPolicyDraft(
    propertyId: UUID,
    payload?: CreatePolicyDraftRequest,
  ) {
    return apiRequest<PolicyVersion>(`/properties/${propertyId}/policies/drafts`, {
      method: "POST",
      body: payload ?? {},
    });
  },
  updatePolicyDraft(
    propertyId: UUID,
    versionId: UUID,
    payload: UpdatePolicyDraftRequest,
  ) {
    return apiRequest<PolicyVersion>(
      `/properties/${propertyId}/policies/drafts/${versionId}`,
      {
        method: "PATCH",
        body: payload,
      },
    );
  },
  discardPolicyDraft(
    propertyId: UUID,
    versionId: UUID,
    params: { revision: number },
  ) {
    return apiRequest<void>(
      `/properties/${propertyId}/policies/drafts/${versionId}${buildQuery(params)}`,
      { method: "DELETE" },
    );
  },
  previewPolicyDraft(
    propertyId: UUID,
    versionId: UUID,
    payload: PolicyPreviewRequest,
  ) {
    return apiRequest<PolicyPreview>(
      `/properties/${propertyId}/policies/drafts/${versionId}/preview`,
      {
        method: "POST",
        body: payload,
      },
    );
  },
  publishPolicyDraft(
    propertyId: UUID,
    versionId: UUID,
    payload: PublishPolicyRequest,
  ) {
    return apiRequest<PolicyVersion>(
      `/properties/${propertyId}/policies/drafts/${versionId}/publish`,
      {
        method: "POST",
        body: payload,
      },
    );
  },
  setPolicyActivation(
    propertyId: UUID,
    payload: PolicyActivationRequest,
  ) {
    return apiRequest<PolicyOverview>(
      `/properties/${propertyId}/policies/activation`,
      {
        method: "PUT",
        body: payload,
      },
    );
  },
  listGuests(
    propertyId: UUID,
    params?: { q?: string; cursor?: string; limit?: number },
  ) {
    return apiRequest<PaginatedResponse<GuestSummary>>(
      `/properties/${propertyId}/guests${buildQuery(params)}`,
    );
  },
  createGuest(
    propertyId: UUID,
    payload: {
      firstName: string;
      lastName: string;
      email: string;
      phone?: string;
      preferences?: string;
    },
  ) {
    return apiRequest<GuestSummary>(`/properties/${propertyId}/guests`, {
      method: "POST",
      body: payload,
    });
  },
  updateGuest(
    propertyId: UUID,
    guestId: UUID,
    payload: Schemas["GuestUpdate"],
  ) {
    return apiRequest<GuestSummary>(
      `/properties/${propertyId}/guests/${guestId}`,
      { method: "PATCH", body: payload },
    );
  },

  // Materials, Suppliers, Stock Balances & Movements
  listMaterials(propertyId: UUID, params?: { q?: string; cursor?: string; limit?: number }) {
    return apiRequest<PaginatedResponse<MaterialItem>>(
      `/properties/${propertyId}/materials${buildQuery(params)}`,
    );
  },
  createMaterial(
    propertyId: UUID,
    payload: {
      sku: string;
      name: string;
      categoryName: string;
      baseUnit: string;
      reorderThreshold: number;
      supplierId?: UUID;
    },
  ) {
    return apiRequest<MaterialItem>(`/properties/${propertyId}/materials`, {
      method: "POST",
      body: payload,
    });
  },
  listSuppliers(propertyId: UUID) {
    return apiRequest<PaginatedResponse<Supplier>>(
      `/properties/${propertyId}/suppliers`,
    );
  },
  createSupplier(
    propertyId: UUID,
    payload: {
      name: string;
      contactEmail?: string;
      contactPhone?: string;
      leadTimeDays?: number;
    },
  ) {
    return apiRequest<Supplier>(`/properties/${propertyId}/suppliers`, {
      method: "POST",
      body: payload,
    });
  },
  listStorageLocations(propertyId: UUID) {
    return apiRequest<PaginatedResponse<StorageLocation>>(
      `/properties/${propertyId}/storage-locations`,
    );
  },
  listDepartments(propertyId: UUID) {
    return apiRequest<PaginatedResponse<Department>>(
      `/properties/${propertyId}/departments`,
    );
  },
  listStockBalances(
    propertyId: UUID,
    params?: { q?: string; lowStockOnly?: boolean; locationId?: UUID; cursor?: string; limit?: number },
  ) {
    return apiRequest<PaginatedResponse<StockBalance>>(
      `/properties/${propertyId}/stock-balances${buildQuery(params)}`,
    );
  },
  listStockMovements(
    propertyId: UUID,
    params?: { materialId?: UUID; movementType?: StockMovementType; cursor?: string; limit?: number },
  ) {
    return apiRequest<PaginatedResponse<StockMovement>>(
      `/properties/${propertyId}/stock-movements${buildQuery(params)}`,
    );
  },
  createStockMovement(propertyId: UUID, payload: CreateStockMovementRequest) {
    return apiRequest<CreateStockMovementResponse>(
      `/properties/${propertyId}/stock-movements`,
      { method: "POST", body: payload },
    );
  },
  listLowStockAlerts(propertyId: UUID) {
    return apiRequest<PaginatedResponse<LowStockAlert>>(
      `/properties/${propertyId}/low-stock-alerts`,
    );
  },

  // Billing, Folios, Invoices, Payments, Refunds, Receipts
  listFolios(
    propertyId: UUID,
    params?: { q?: string; status?: "open" | "settled" | "closed"; cursor?: string; limit?: number },
  ) {
    return apiRequest<PaginatedResponse<FolioSummary>>(
      `/properties/${propertyId}/folios${buildQuery(params)}`,
    );
  },
  getFolio(propertyId: UUID, folioId: UUID) {
    return apiRequest<FolioDetail>(`/properties/${propertyId}/folios/${folioId}`);
  },
  postFolioCharge(
    propertyId: UUID,
    folioId: UUID,
    payload: {
      kind: FolioEntryKind;
      description: string;
      businessDate: BusinessDate;
      amountMinor: number;
      currency: string;
    },
  ) {
    return apiRequest<FolioDetail>(
      `/properties/${propertyId}/folios/${folioId}/charges`,
      { method: "POST", body: payload },
    );
  },
  issueInvoice(propertyId: UUID, folioId: UUID) {
    return apiRequest<InvoiceDetail>(
      `/properties/${propertyId}/folios/${folioId}/invoices`,
      { method: "POST", body: {} },
    );
  },
  getInvoice(propertyId: UUID, invoiceId: UUID) {
    return apiRequest<InvoiceDetail>(
      `/properties/${propertyId}/invoices/${invoiceId}`,
    );
  },
  recordPayment(
    propertyId: UUID,
    folioId: UUID,
    payload: RecordPaymentRequest,
    idempotencyKey: string,
  ) {
    return apiRequestWithMeta<PaymentRecord | AsyncOperationResponse>(
      `/properties/${propertyId}/folios/${folioId}/payments`,
      {
        method: "POST",
        body: payload,
        idempotencyKey,
      },
    );
  },
  recordRefund(
    propertyId: UUID,
    paymentId: UUID,
    payload: RecordRefundRequest,
    idempotencyKey: string,
  ) {
    return apiRequestWithMeta<RefundRecord | AsyncOperationResponse>(
      `/properties/${propertyId}/payments/${paymentId}/refunds`,
      {
        method: "POST",
        body: payload,
        idempotencyKey,
      },
    );
  },
  getReceipt(propertyId: UUID, receiptId: UUID) {
    return apiRequest<ReceiptDetail>(
      `/properties/${propertyId}/receipts/${receiptId}`,
    );
  },

  // Reports
  getDashboardReport(
    propertyId: UUID,
    params: {
      from: BusinessDate;
      end?: BusinessDate;
      to?: BusinessDate;
      granularity?: ReportGranularity;
      calculation?: ReportCalculationBasis;
    },
  ) {
    return apiRequest<PropertyReportResponse>(
      `/properties/${propertyId}/reports/dashboard${buildQuery(params)}`,
    );
  },
};
