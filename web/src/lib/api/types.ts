export type UUID = string;
export type BusinessDate = string; // YYYY-MM-DD (property-local)
export type IsoTimestamp = string; // RFC 3339 UTC

export interface Money {
  amountMinor: number;
  currency: string;
}

export interface PaginatedResponse<T> {
  items: T[];
  nextCursor?: string | null;
}

export interface AsyncOperationResponse {
  operationId: UUID;
  statusUrl: string;
  status: "pending" | "processing" | "succeeded" | "failed";
  result?: unknown;
  error?: ProblemDetails;
}

export interface ProblemFieldError {
  field: string;
  message: string;
  code?: string;
}

export interface ProblemDetails {
  type?: string;
  title?: string;
  status: number;
  code: string;
  detail: string;
  requestId?: string;
  fieldErrors?: Record<string, string | string[]> | ProblemFieldError[];
  currentRevision?: number;
  currentFeeMinor?: number;
  policyFeeMinor?: number;
  latestEffectiveFrom?: IsoTimestamp;
  latestVersionId?: UUID;
  [extra: string]: unknown;
}

// ============================================================================
// Identity, Sessions, and Platform
// ============================================================================

export interface AssignedProperty {
  propertyId: UUID;
  name: string;
  slug: string;
  currency: string;
  timeZone: string;
  published?: boolean;
}

export interface SessionMeResponse {
  identityId: UUID;
  email: string;
  fullName: string;
  tenantId: UUID | null;
  tenantName?: string | null;
  isPlatformAdmin: boolean;
  roleNames: string[];
  permissions: string[];
  assignedProperties: AssignedProperty[];
}

export interface RegisterBusinessRequest {
  businessName: string;
  legalName?: string;
  ownerFullName: string;
  ownerEmail: string;
  ownerPassword: string;
  defaultCurrency?: string;
  defaultTimeZone?: string;
}

export interface RegisterBusinessResponse {
  tenantId: UUID;
  ownerId: UUID;
  businessName: string;
}

export interface CreateSessionRequest {
  email: string;
  password: string;
  scope?: "platform" | "hotel";
}

export interface PlatformTenantSummary {
  tenantId: UUID;
  name: string;
  legalName?: string;
  status: "active" | "suspended" | "onboarding";
  propertyCount: number;
  activeStaffCount: number;
  createdAt: IsoTimestamp;
}

export interface PlatformTenantDetail extends PlatformTenantSummary {
  supportEmail?: string | null;
  brandingPrimaryColor?: string | null;
  properties: PlatformPropertySummary[];
}

export interface PlatformPropertySummary {
  propertyId: UUID;
  tenantId: UUID;
  tenantName?: string;
  name: string;
  slug: string;
  currency: string;
  timeZone: string;
  roomCount: number;
  published: boolean;
  createdAt: IsoTimestamp;
}

export interface AuditEvent {
  auditEventId: UUID;
  tenantId?: UUID | null;
  propertyId?: UUID | null;
  actorIdentityId?: UUID | null;
  actorEmail?: string | null;
  action: string;
  resourceType: string;
  resourceId?: string | null;
  reason?: string | null;
  requestId?: string | null;
  occurredAt: IsoTimestamp;
  metadata?: Record<string, unknown>;
}

export interface PlatformSettings {
  defaultHoldMinutes: number;
  lookupRateLimitPerMinute: number;
  allowNewTenantRegistrations: boolean;
  maintenanceBanner?: string | null;
  updatedAt?: IsoTimestamp | null;
}

// ============================================================================
// Tenant Branding, Staff, Roles
// ============================================================================

export interface TenantSettings {
  tenantId: UUID;
  businessName: string;
  legalName: string;
  supportEmail: string;
  brandPrimaryColor: string;
  logoUrl?: string | null;
  invoiceFooterText?: string | null;
  defaultHoldMinutes: number;
  updatedAt?: IsoTimestamp;
}

export interface StaffMember {
  staffId: UUID;
  identityId: UUID;
  fullName: string;
  email: string;
  status: "active" | "invited" | "disabled";
  roleIds: UUID[];
  roleNames: string[];
  permissions: string[];
  assignedPropertyIds: UUID[];
  createdAt: IsoTimestamp;
}

export interface RoleDefinition {
  roleId: UUID;
  name: string;
  description: string;
  permissions: string[];
}

export interface CreateStaffRequest {
  fullName: string;
  email: string;
  password?: string;
  roleIds: UUID[];
  assignedPropertyIds: UUID[];
}

export interface UpdateStaffRequest {
  fullName?: string;
  status?: "active" | "disabled";
  roleIds?: UUID[];
  assignedPropertyIds?: UUID[];
}

// ============================================================================
// Properties, Rooms, Rates, Calendar
// ============================================================================

export interface PropertyDetail {
  propertyId: UUID;
  tenantId: UUID;
  name: string;
  slug: string;
  description?: string;
  address?: string;
  currency: string;
  timeZone: string;
  arrivalCutoffTime: string;
  noShowCutoffTime: string;
  holdDurationMinutes: number;
  published: boolean;
}

export interface Building {
  buildingId: UUID;
  propertyId: UUID;
  name: string;
  code: string;
}

export interface Floor {
  floorId: UUID;
  buildingId: UUID;
  propertyId: UUID;
  name: string;
  levelNumber: number;
}

export interface RoomType {
  roomTypeId: UUID;
  propertyId: UUID;
  name: string;
  code: string;
  description?: string;
  maxOccupancy: number;
  baseRate: Money;
  amenities: string[];
}

export type RoomOperationalStatus =
  | "available"
  | "cleaning"
  | "maintenance"
  | "out_of_service";

export interface Room {
  roomId: UUID;
  propertyId: UUID;
  roomTypeId: UUID;
  roomTypeName?: string;
  buildingId?: UUID | null;
  floorId?: UUID | null;
  roomNumber: string;
  operationalStatus: RoomOperationalStatus;
  notes?: string | null;
}

export interface RatePlan {
  ratePlanId: UUID;
  propertyId: UUID;
  roomTypeId: UUID;
  name: string;
  code: string;
  nightlyRate: Money;
  refundable: boolean;
  active: boolean;
}

export interface SeasonalRule {
  seasonalRuleId: UUID;
  propertyId: UUID;
  ratePlanId?: UUID | null;
  roomTypeId?: UUID | null;
  name: string;
  startDate: BusinessDate;
  endDate: BusinessDate;
  adjustmentType: "fixed_minor" | "percentage" | "override_minor";
  adjustmentValue: number;
}

export interface CalendarAllocationInterval {
  allocationId: UUID;
  reservationId: UUID | null; // null for unconfirmed holds
  bookingReference: string | null;
  guestName: string | null;
  status: ReservationStatus;
  startDate: BusinessDate;
  endDate: BusinessDate; // half-open [startDate, endDate)
}

export interface CalendarOperationalInterval {
  intervalId: UUID;
  status: RoomOperationalStatus;
  startDate: BusinessDate;
  endDate: BusinessDate;
  reason?: string | null;
}

export interface CalendarRoomRow {
  roomId: UUID;
  roomNumber: string;
  roomTypeId: UUID;
  roomTypeName: string;
  floorName?: string | null;
  operationalStatus: RoomOperationalStatus;
  allocations: CalendarAllocationInterval[];
  operationalIntervals: CalendarOperationalInterval[];
}

export interface PropertyCalendarResponse {
  propertyId: UUID;
  from: BusinessDate;
  to: BusinessDate;
  currency: string;
  timeZone: string;
  rooms: CalendarRoomRow[];
}

// ============================================================================
// Customer Public Booking
// ============================================================================

export interface PublicRoomTypeCatalog {
  roomTypeId: UUID;
  name: string;
  code: string;
  description?: string;
  maxOccupancy: number;
  startingRate: Money;
  amenities: string[];
  imageUrl?: string | null;
}

export interface PublicPropertyProfile {
  propertyId: UUID;
  slug: string;
  name: string;
  description?: string;
  address?: string;
  currency: string;
  timeZone: string;
  checkInTime?: string;
  checkOutTime?: string;
  brandPrimaryColor?: string | null;
  logoUrl?: string | null;
  roomTypes: PublicRoomTypeCatalog[];
}

export interface PublicRoomTypeAvailability {
  roomTypeId: UUID;
  roomTypeName: string;
  code: string;
  maxOccupancy: number;
  availableCount: number;
  nightlyBreakdown: Array<{
    businessDate: BusinessDate;
    rate: Money;
  }>;
  totalPerRoom: Money;
  amenities: string[];
}

export interface PublicAvailabilityResponse {
  slug: string;
  arrival: BusinessDate;
  departure: BusinessDate;
  nights: number;
  adults: number;
  children: number;
  currency: string;
  roomTypes: PublicRoomTypeAvailability[];
}

export interface CreateHoldRequest {
  arrival: BusinessDate;
  departure: BusinessDate;
  adults: number;
  children?: number;
  roomLines: Array<{
    roomTypeId: UUID;
    quantity: number;
    ratePlanId?: UUID;
  }>;
}

export interface HoldQuoteLine {
  roomTypeId: UUID;
  roomTypeName: string;
  quantity: number;
  nights: number;
  subtotal: Money;
}

export interface CreateHoldResponse {
  holdToken: string;
  expiresAt: IsoTimestamp;
  arrival: BusinessDate;
  departure: BusinessDate;
  lines: HoldQuoteLine[];
  roomSubtotal: Money;
  feesTotal: Money | null;
  taxTotal: Money | null;
  grandTotal: Money;
  taxBreakdown?: TaxBreakdownLine[];
  policy?: AgreedTerms;
}

export interface CreatePublicBookingRequest {
  holdToken: string;
  primaryGuest: {
    firstName: string;
    lastName: string;
    email: string;
    phone?: string;
  };
  additionalGuests?: Array<{
    firstName: string;
    lastName: string;
  }>;
  specialRequests?: string;
  payment?: {
    method: "simulated_card" | "pay_at_property";
    simulatorToken?: "sim_approve" | "sim_decline" | "sim_async_approve" | "sim_async_decline" | "sim_timeout";
  };
}

export interface CreatePublicBookingResponse {
  bookingReference: string;
  reservationId: UUID;
  reservationState: ReservationStatus;
  paymentState: PaymentStatus;
  confirmedTotal: Money;
  arrival: BusinessDate;
  departure: BusinessDate;
  propertyName: string;
  operationId?: UUID | null;
  statusUrl?: string | null;
  paymentAmount?: Money;
  paymentFailureCode?: string;
  policyVersionId?: UUID;
  agreedTerms?: AgreedTerms;
  taxBreakdown?: TaxBreakdownLine[];
}

export interface ReservationLookupRequest {
  bookingReference: string;
  email: string;
}

export interface PublicReservationLookupResponse {
  bookingReference: string;
  propertyName: string;
  propertySlug: string;
  reservationState: ReservationStatus;
  paymentState: PaymentStatus;
  arrival: BusinessDate;
  departure: BusinessDate;
  guestName: string;
  roomSummary: Array<{
    roomTypeName: string;
    quantity: number;
  }>;
  confirmedTotal: Money;
  balanceDue: Money;
  taxTotal?: Money;
  agreedTerms?: AgreedTerms;
}

// ============================================================================
// Staff Reservations and Guests
// ============================================================================

export type ReservationStatus =
  | "hold"
  | "confirmed"
  | "checked_in"
  | "checked_out"
  | "cancelled"
  | "no_show";

export type PaymentStatus =
  | "unpaid"
  | "pending"
  | "authorized"
  | "partially_paid"
  | "paid"
  | "refunded"
  | "partially_refunded"
  | "failed";

export interface ReservationRoomAssignment {
  allocationId: UUID;
  roomLineId: UUID;
  roomTypeId: UUID;
  roomTypeName: string;
  roomId: UUID;
  roomNumber: string;
  startDate: BusinessDate;
  endDate: BusinessDate;
  nightlySnapshotTotal: Money;
}

export interface ReservationSummary {
  reservationId: UUID;
  propertyId: UUID;
  bookingReference: string;
  source: "direct_web" | "walk_in" | "phone" | "corporate" | "other";
  status: ReservationStatus;
  paymentStatus: PaymentStatus;
  arrival: BusinessDate;
  departure: BusinessDate;
  primaryGuestId: UUID;
  primaryGuestName: string;
  primaryGuestEmail?: string | null;
  roomCount: number;
  roomNumbers: string[];
  confirmedTotal: Money;
  originalTotal?: Money | null;
  folioId?: UUID | null;
  createdAt: IsoTimestamp;
}

export interface ReservationDetail extends ReservationSummary {
  adults: number;
  children: number;
  specialRequests?: string | null;
  discountMinor?: number;
  policyVersionId?: UUID;
  agreedTerms?: AgreedTerms;
  taxBreakdown?: TaxBreakdownLine[];
  assignments: ReservationRoomAssignment[];
  guests: GuestSummary[];
  history: Array<{
    eventId: UUID;
    action: string;
    actorEmail?: string | null;
    reason?: string | null;
    occurredAt: IsoTimestamp;
  }>;
}

export interface CreateStaffReservationRequest {
  source: "walk_in" | "phone" | "corporate" | "other";
  arrival: BusinessDate;
  departure: BusinessDate;
  adults: number;
  children?: number;
  primaryGuest: {
    guestId?: UUID;
    firstName: string;
    lastName: string;
    email: string;
    phone?: string;
  };
  roomLines: Array<{
    roomTypeId: UUID;
    roomId?: UUID;
    quantity: number;
  }>;
  discountMinor?: number;
  specialRequests?: string;
}

export interface GuestSummary {
  guestId: UUID;
  propertyId: UUID | null;
  firstName: string;
  lastName: string;
  email: string | null;
  phone?: string | null;
  preferences?: string | null;
  stayCount: number;
  createdAt: IsoTimestamp;
}

// ============================================================================
// Materials, Suppliers, Stock Balances & Movements
// ============================================================================

export interface MaterialItem {
  materialId: UUID;
  propertyId?: UUID | null;
  sku: string;
  name: string;
  categoryName: string;
  baseUnit: string;
  reorderThreshold: number;
  supplierId?: UUID | null;
  supplierName?: string | null;
  active: boolean;
}

export interface Supplier {
  supplierId: UUID;
  name: string;
  contactEmail?: string | null;
  contactPhone?: string | null;
  leadTimeDays?: number | null;
}

export interface StorageLocation {
  locationId: UUID;
  propertyId: UUID;
  name: string;
  code: string;
}

export interface Department {
  departmentId: UUID;
  propertyId: UUID;
  name: string;
  code: string;
}

export interface StockBalance {
  balanceId: UUID;
  propertyId: UUID;
  materialId: UUID;
  materialName: string;
  sku: string;
  baseUnit: string;
  locationId: UUID;
  locationName: string;
  lotCode?: string | null;
  expiresOn?: BusinessDate | null;
  quantity: number;
  reorderThreshold: number;
  isLowStock: boolean;
  updatedAt: IsoTimestamp;
}

export type StockMovementType = "receipt" | "consumption" | "transfer" | "adjustment" | "waste";

export interface StockMovement {
  movementId: UUID;
  propertyId: UUID;
  movementType: StockMovementType;
  materialId: UUID;
  materialName: string;
  baseUnit: string;
  quantityDelta: number;
  fromLocationId?: UUID | null;
  fromLocationName?: string | null;
  toLocationId?: UUID | null;
  toLocationName?: string | null;
  departmentId?: UUID | null;
  departmentName?: string | null;
  roomId?: UUID | null;
  roomNumber?: string | null;
  lotCode?: string | null;
  reason?: string | null;
  actorEmail?: string | null;
  occurredAt: IsoTimestamp;
}

export interface CreateStockMovementRequest {
  movementType: StockMovementType;
  materialId: UUID;
  quantity: number;
  fromLocationId?: UUID;
  toLocationId?: UUID;
  departmentId?: UUID;
  roomId?: UUID;
  lotCode?: string;
  expiresOn?: BusinessDate;
  reason: string;
}

export interface CreateStockMovementResponse {
  movementIds: UUID[];
  updatedBalances: StockBalance[];
}

export interface LowStockAlert {
  alertId: UUID;
  propertyId: UUID;
  materialId: UUID;
  materialName: string;
  sku: string;
  baseUnit: string;
  currentQuantity: number;
  reorderThreshold: number;
  locationName?: string | null;
  triggeredAt: IsoTimestamp;
}

// ============================================================================
// Billing, Folios, Invoices, Payments, Refunds, Receipts, Reports
// ============================================================================

export type FolioEntryKind =
  | "room_charge"
  | "room_discount"
  | "room_credit"
  | "fee"
  | "tax"
  | "service_charge";

export interface FolioEntry {
  entryId: UUID;
  folioId: UUID;
  kind: FolioEntryKind;
  description: string;
  businessDate: BusinessDate;
  amount: Money; // negative for credits/discounts
  createdAt: IsoTimestamp;
}

export interface PaymentRecord {
  paymentId: UUID;
  folioId: UUID;
  amount: Money;
  refundedTotal: Money;
  method: "cash" | "card_terminal" | "bank_transfer" | "simulated_online";
  status: "pending" | "captured" | "failed" | "refunded" | "partially_refunded";
  providerOperationId?: string | null;
  receiptId?: UUID | null;
  createdAt: IsoTimestamp;
}

export interface RefundRecord {
  refundId: UUID;
  paymentId: UUID;
  amount: Money;
  reason: string;
  status: "pending" | "succeeded" | "failed";
  createdAt: IsoTimestamp;
}

export interface InvoiceSummary {
  invoiceId: UUID;
  invoiceNumber: string;
  folioId: UUID;
  issuedAt: IsoTimestamp;
  businessDate: BusinessDate;
  total: Money;
  taxTotal: Money | null;
  status: "issued" | "voided";
}

export interface InvoiceDetail extends InvoiceSummary {
  propertyName: string;
  guestName: string;
  guestEmail?: string | null;
  bookingReference?: string | null;
  lines: Array<{
    lineId: UUID;
    description: string;
    businessDate: BusinessDate;
    quantity: number;
    unitAmount: Money;
    lineTotal: Money;
  }>;
  footerText?: string | null;
  policyVersionId?: UUID | null;
  numbering?: {
    prefix: string;
    minDigits: number;
    sequence: number;
  } | null;
  taxBreakdown?: TaxBreakdownLine[] | null;
}

export interface ReceiptDetail {
  receiptId: UUID;
  receiptNumber: string;
  paymentId: UUID;
  folioId: UUID;
  propertyName: string;
  guestName: string;
  bookingReference?: string | null;
  amount: Money;
  method: string;
  issuedAt: IsoTimestamp;
}

export interface FolioSummary {
  folioId: UUID;
  propertyId: UUID;
  reservationId?: UUID | null;
  bookingReference?: string | null;
  guestName: string;
  status: "open" | "settled" | "closed";
  chargesTotal: Money;
  paymentsTotal: Money;
  refundsTotal: Money;
  balanceDue: Money;
  updatedAt: IsoTimestamp;
}

export interface FolioDetail extends FolioSummary {
  entries: FolioEntry[];
  payments: PaymentRecord[];
  refunds: RefundRecord[];
  invoices: InvoiceSummary[];
}

export interface RecordPaymentRequest {
  amountMinor: number;
  currency: string;
  method: "cash" | "card_terminal" | "bank_transfer" | "simulated_online";
  simulatorToken?: "sim_approve" | "sim_decline" | "sim_async_approve" | "sim_async_decline";
  note?: string;
}

export interface RecordRefundRequest {
  amountMinor: number;
  currency: string;
  reason: string;
}

export type ReportGranularity = "daily" | "weekly" | "monthly";
export type ReportCalculationBasis = "legacy" | "stay_night";

export interface ReportCalculation {
  basis: ReportCalculationBasis;
  version: string;
  status: "approved_baseline" | "preview_pending_signoff";
  dateBasis: "posting_business_date" | "stay_night";
  range: {
    from: BusinessDate;
    toInclusive: BusinessDate;
    endExclusive: BusinessDate;
    requestedWith: "to" | "end";
  };
  definitions: Record<string, string>;
}

export interface ReportPeriodRow {
  periodStart: BusinessDate;
  periodEnd: BusinessDate;
  occupiedRoomNights: number;
  sellableRoomNights: number;
  outOfServiceRoomNights: number;
  occupancyRate: number | null; // null if sellableRoomNights === 0
  lodgingRevenue: Money | null; // posted room charges net of discounts & room credits
  feesTotal: Money | null;
  taxTotal: Money | null;
  paymentsCollected: Money | null;
  cashRefunds: Money | null;
  adr: Money | null; // lodgingRevenue / occupiedRoomNights (null if 0)
  revpar: Money | null; // lodgingRevenue / sellableRoomNights (null if 0)
  occupiedRoomRevenue?: Money | null;
  unoccupiedRoomRevenue?: Money | null;
}

export interface PropertyReportResponse {
  propertyId: UUID;
  propertyName?: string;
  currency: string;
  timeZone: string;
  from: BusinessDate;
  to: BusinessDate;
  end?: BusinessDate;
  granularity: ReportGranularity;
  calculation?: ReportCalculation;
  totals: {
    occupiedRoomNights: number;
    sellableRoomNights: number;
    outOfServiceRoomNights: number;
    occupancyRate: number | null;
    lodgingRevenue: Money | null;
    feesTotal: Money | null;
    taxTotal: Money | null;
    paymentsCollected: Money | null;
    cashRefunds: Money | null;
    adr: Money | null;
    revpar: Money | null;
    occupiedRoomRevenue?: Money | null;
    unoccupiedRoomRevenue?: Money | null;
  };
  periods: ReportPeriodRow[];
  notes?: string[];
}

// ============================================================================
// Configurable Hotel Operating Policies
// ============================================================================

export type PolicyTaxMode = "exclusive" | "inclusive";
export type PolicyTaxRounding = "per_night_half_away_from_zero";
export type PolicyFeeKind = "none" | "first_night" | "percent_of_room_total" | "fixed";

export interface PolicyTaxRule {
  mode: PolicyTaxMode;
  rateBps: number;
  rounding: PolicyTaxRounding;
}

export interface PolicyCutoff {
  daysBeforeArrival: number;
  localTime: string; // HH:MM property-local wall-clock time
}

export interface PolicyFee {
  kind: PolicyFeeKind;
  bps?: number;
  amountMinor?: number;
}

export interface PolicyCancellationRule {
  cutoff: PolicyCutoff | null;
  feeBeforeCutoff: PolicyFee;
  feeAfterCutoff: PolicyFee;
}

export interface PolicyNoShowRule {
  earliestLocalTime: string; // HH:MM property-local time on arrival date
  fee: PolicyFee;
}

export interface PolicyInvoiceRule {
  prefix: string;
  minDigits: number;
}

export interface PolicyRules {
  tax: PolicyTaxRule;
  cancellation: PolicyCancellationRule;
  noShow: PolicyNoShowRule;
  invoice: PolicyInvoiceRule;
}

export type PolicyVersionStatus = "draft" | "published";
export type PolicyVersionState = "draft" | "scheduled" | "current" | "superseded";

export interface PolicyVersion {
  policyVersionId: UUID;
  propertyId: UUID;
  versionNo: number | null;
  status: PolicyVersionStatus;
  state: PolicyVersionState;
  isLegacy: boolean;
  rules: PolicyRules;
  revision: number;
  basedOnVersionId?: UUID | null;
  effectiveFrom: IsoTimestamp | null;
  effectiveDate: BusinessDate | null;
  publishedAt: IsoTimestamp | null;
  publishedBy?: string | null;
  publishReason?: string | null;
  signOffReference?: string | null;
  createdAt: IsoTimestamp;
  updatedAt: IsoTimestamp;
}

export interface PolicyActivationState {
  enabled: boolean;
  updatedAt: IsoTimestamp;
  updatedBy: string | null;
}

export interface PolicyOverview {
  propertyId: UUID;
  timeZone: string;
  activation: PolicyActivationState;
  appliesToNewBookings: PolicyVersion;
  current: PolicyVersion;
  scheduled: PolicyVersion[];
  draft: PolicyVersion | null;
  legacyVersionId: UUID;
  evaluatedAt: IsoTimestamp;
}

export interface CreatePolicyDraftRequest {
  basedOnVersionId?: UUID;
  rules?: PolicyRules;
}

export interface UpdatePolicyDraftRequest {
  revision: number;
  rules: PolicyRules;
}

export interface PublishPolicyRequest {
  revision: number;
  effectiveFrom?: IsoTimestamp;
  effectiveDate?: BusinessDate;
  reason: string;
  signOffReference?: string;
}

export interface PolicyActivationRequest {
  enabled: boolean;
  reason: string;
}

export interface PolicyPreviewRequest {
  arrival: BusinessDate;
  departure: BusinessDate;
  rooms: number;
  nightlyRateMinor?: number;
  roomTypeId?: UUID;
  compareToVersionId?: UUID;
}

export interface TaxBreakdownLine {
  mode: PolicyTaxMode | null;
  rateBps: number | null;
  taxable: Money;
  tax: Money;
  unattributed: boolean;
}

export interface PolicyPreviewOutcome {
  policyVersionId: UUID;
  versionNo: number | null;
  isLegacy: boolean;
  roomTotal: Money;
  taxTotal: Money;
  grandTotal: Money;
  taxBreakdown: TaxBreakdownLine[];
  freeCancellationUntil: IsoTimestamp | null;
  cancellationFeeBeforeCutoff: Money;
  cancellationFeeAfterCutoff: Money;
  noShowFrom: IsoTimestamp;
  noShowFee: Money;
  nextInvoiceNumber: string;
}

export interface PolicyPreview {
  sample: {
    arrival: BusinessDate;
    departure: BusinessDate;
    nights: number;
    rooms: number;
    nightlyRate: Money;
  };
  draft: PolicyPreviewOutcome;
  compareTo: PolicyPreviewOutcome;
}

export interface PolicyHistoryItem {
  eventId: UUID;
  action: "published" | "activation_enabled" | "activation_disabled";
  policyVersionId: UUID | null;
  versionNo: number | null;
  previousVersionId: UUID | null;
  previousVersionNo: number | null;
  effectiveFrom: IsoTimestamp | null;
  reason: string;
  signOffReference: string | null;
  actorEmail: string | null;
  occurredAt: IsoTimestamp;
}

export interface AgreedTerms {
  policyVersionId: UUID;
  versionNo: number;
  legacy: boolean;
  backfilled?: boolean;
  timeZone: string;
  tax: PolicyTaxRule;
  cancellation: PolicyCancellationRule;
  noShow: PolicyNoShowRule;
  freeCancellationUntil: IsoTimestamp | null;
  noShowFrom: IsoTimestamp;
}

export interface PolicyOverride {
  feeAmountMinor?: number;
  ignoreCutoff?: boolean;
  reason: string;
}

export interface PolicyCommandRequest {
  reason: string;
  expectedFeeMinor?: number;
  override?: PolicyOverride;
}

export interface PolicyAssessment {
  action: "cancel" | "no_show";
  reservationId: UUID;
  reservationStatus: ReservationStatus;
  allowed: boolean;
  blockedBy: {
    code: string;
    detail: string;
  } | null;
  policyVersionId: UUID;
  versionNo: number | null;
  isLegacy: boolean;
  evaluatedAt: IsoTimestamp;
  timeZone: string;
  cutoffAt: IsoTimestamp | null;
  beforeCutoff: boolean | null;
  fee: {
    kind: PolicyFeeKind;
    method: "none" | "retained_nights" | "fee_charge";
    amount: Money;
  };
  estimatedCredits: Money;
  estimatedBalanceAfter: Money;
  roomsReleased: Array<{
    roomId: UUID;
    roomNumber: string;
    startDate: BusinessDate;
    endDate: BusinessDate;
  }>;
  override: {
    permitted: boolean;
    cutoffOverridable: boolean;
    feeReducible: boolean;
  };
}
