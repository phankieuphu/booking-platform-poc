# User guide

The web app (`web/`) serves three portals from one origin:

| Portal | URL (local) | Who |
|---|---|---|
| Landing page | http://localhost:3000/ | Links to all portals |
| Platform administration | http://localhost:3000/platform/sign-in | Platform administrators |
| Hotel operations | http://localhost:3000/hotel/sign-in | Hotel staff of a tenant |
| Guest booking | http://localhost:3000/book and http://localhost:3000/lookup | Guests, no account needed |

Start the stack with `docker compose up --build` from the repository root. The `seed` service loads the
demo data described below. You can re-run it safely; it skips tenants that already exist.

## Demo accounts (seed)

Every account uses the password **`Password123!`** (override with `SEED_PASSWORD`). Accounts come from
`backend/cmd/seed/main.go`.

| Email | Portal | Tenant | Role | Properties |
|---|---|---|---|---|
| `admin@platform.local` | Platform | none | Platform administrator | none |
| `owner@harbor.test` | Hotel | Harbor Hotels | Owner (all permissions, including `properties.all`) | All |
| `manager@harbor.test` | Hotel | Harbor Hotels | Manager | Harbor Grand |
| `frontdesk@harbor.test` | Hotel | Harbor Hotels | Receptionist | Harbor Grand |
| `housekeeping@harbor.test` | Hotel | Harbor Hotels | Housekeeping | Harbor Grand |
| `accounts@harbor.test` | Hotel | Harbor Hotels | Accountant | Harbor Grand, Harbor Inn Airport |
| `airport@harbor.test` | Hotel | Harbor Hotels | Receptionist | Harbor Inn Airport |
| `owner@alpine.test` | Hotel | Alpine Lodges | Owner | All |
| `reception@alpine.test` | Hotel | Alpine Lodges | Receptionist | Alpine Chalet |
| `owner@sakura.test` | Hotel | Sakura Stays | Owner | All |
| `manager@sakura.test` | Hotel | Sakura Stays | Manager | Sakura Kyoto |
| `cleaning@sakura.test` | Hotel | Sakura Stays | Housekeeping | Sakura Kyoto |

**Published properties** (public slugs for `/book/<slug>`):

| Slug | Tenant | Currency, time zone | Tax | Room types (rooms) |
|---|---|---|---|---|
| `harbor-grand` | Harbor Hotels | USD, America/New_York | 8.75% | Standard Queen (101 to 104), Deluxe King (201 to 203), Harbor Suite (A301) |
| `harbor-airport` | Harbor Hotels | USD, America/Chicago | 0% | Standard Double (11 to 15) |
| `alpine-chalet` | Alpine Lodges | CHF, Europe/Zurich | 3.8% | Twin Room (T1 to T3), Family Room (F1, F2) |
| `sakura-kyoto` | Sakura Stays | JPY, Asia/Tokyo | 10% | Japanese Tatami Room (301 to 304), Western Twin (201, 202) |

Each room type has a public **Flexible** rate plan and a staff-only **Corporate** plan (85% of the base
rate). Each property has a **Summer peak** seasonal rule (+20%, July 1 to September 1 of the current year).

**Sample operations** on the first property of each tenant (Harbor Grand, Alpine Chalet, Sakura Kyoto),
with dates relative to the property's today:

- An in-house walk-in guest (Ada Lovelace), checked in today for 3 nights, with a cash deposit of 100.00
  (10000 minor units).
- Upcoming bookings: Grace Hopper (phone, +2 to +5 days) and Alan Turing (corporate, +7 to +9 days).
- A cancelled booking: Edsger Dijkstra (+10 to +12 days, "guest changed plans").
- A maintenance block on the last room, from +14 to +16 days ("carpet replacement").
- Materials Bath towel, Soap bar 50g, and Detergent 5L, with supplier CleanCo Supplies, storage locations
  Main store (`MAIN`) and Floor 1 closet (`F1`), and department Housekeeping (`HK`). Each material has an
  opening receipt, a transfer to F1, and a consumption attributed to a room.

## What each role can do

Hotel navigation items appear only when your session has a matching permission. The API enforces the same
rules. A page you can open but whose action you lack the permission for returns an error. A property you are
not assigned to behaves as if it does not exist.

| Role | Main areas |
|---|---|
| Owner | Everything, across all properties: settings, staff, properties, operations, billing, reports, audit |
| Manager | Assigned properties: setup, rooms, rates, reservations, stays, discounts, guests, stock, billing including refunds, financial reports, audit |
| Receptionist | Reservations, check-in and check-out, room status, guests, collecting payments, stock view, operational reports |
| Housekeeping | Room status and maintenance, reservation view, recording stock movements |
| Accountant | Folios, payments, refunds, invoices, financial reports, reservation and guest view |

---

## Platform portal (`/platform`)

Sign in at `/platform/sign-in` with `admin@platform.local`. Platform admins cannot see tenant guests,
reservations, folios, or stock. Every view is recorded in the platform audit log.

- **Tenants** (`/platform/tenants`): the tenant directory with status. Open a tenant for its properties
  (status, currency and time zone, room counts, link to the public portal), active staff count, and recent
  tenant audit events.
- **Properties** (`/platform/properties`): every property across tenants.
- **Audit & Activity** (`/platform/audit`): platform and tenant audit events.
- **Platform Settings** (`/platform/settings`): platform-wide key/value settings.

## Hotel portal (`/hotel`)

### Get started

1. **Register a business** at `/hotel/register` (`POST /businesses`). This creates the tenant, the owner
   account, and the five default roles. Or sign in at `/hotel/sign-in` with a seeded account.
2. Sign-in opens your first active tenant. The API also accepts a `tenantId` at sign-in and
   `PATCH /sessions/current` for staff who belong to several businesses. Choose the **active property** in
   the header switcher. The header also links to that property's **Public Booking Page**.

### Set up a property (Owner, Manager)

On **Properties & Rooms** (`/hotel/properties`):

1. **Add Property**: name, slug, time zone, currency, check-in and check-out times. The time zone defines the
   property's *business date*, which drives check-in eligibility, no-show cutoffs, and the dates of folio
   postings and reports.
2. Add **Buildings** and **Floors** (optional), then **Create Room Type** (code, occupancy limits, base rate)
   and **Add Physical Room** (number, type, floor).
3. Add **Rate Plans**. A public plan is bookable online, and a non-public plan is staff-only. Add **Seasonal
   Pricing Rules** (percentage, fixed amount, or override for a date range and weekdays).
4. **Publish** the property so that `/book/<slug>` works. Draft and archived properties are not public.
5. Property settings include the hold duration (default 10 minutes), arrival and no-show cutoffs, and tax
   rate (default 0).

### Daily front desk (Receptionist, Manager)

- **Dashboard** (`/hotel/dashboard`): today's arrivals, occupancy, stock alerts, and quick links. With
  `reports.financial` it also shows lodging revenue and RevPAR.
- **Room Calendar** (`/hotel/calendar`): a grid of rooms by business date with allocations and blocks. Set a
  room's operational status here: Available, Cleaning, Maintenance, or Out of Service. Maintenance and Out
  of Service create a block for a date range and require a reason. They are refused if the range overlaps
  bookings.
- **Reservations** (`/hotel/reservations`): search, filter, and sort. **New Walk-In / Direct Reservation**
  takes the source (walk-in, phone, corporate, other), dates, party, room types, and guest. Rooms are assigned
  immediately, and the booking fails if inventory is gone.
- **Reservation detail** (`/hotel/reservations/<id>`) shows room allocations, the confirmed nightly price
  snapshot, and the audit history. Front-desk stay actions:
  - **Check in**: allowed from the arrival date. The room must be clean or inspected unless you confirm that
    it is not ready. For single-room bookings you can pick the room at check-in.
  - **Transfer Physical Room**: choose a replacement room, an effective date, and a reason, and optionally
    reprice. For in-house guests the stay is split at the effective date.
  - **Modify Stay Dates**: upcoming stays can change both dates. In-house stays can change only the
    departure. Overlapping nights keep their price unless you reprice.
  - **Check out**: frees the room (set to cleaning). An early departure credits the remaining nights.
  - **Cancel** (upcoming only, reason required): releases rooms and credits all nights. It does not refund
    money automatically. Refund separately in billing.
  - **No-show**: available after the no-show cutoff on the arrival date. The first night is kept, and later
    nights are credited.
- **Guests** (`/hotel/guests`): profiles visible to the property, either created there or linked to its
  reservations. Bookings made online always create a new profile.

### Housekeeping

Use **Room Calendar** or **Properties & Rooms** to mark rooms Cleaning, Available (clean), Maintenance, or Out
of Service. Use **Stock & Suppliers** to record consumption from a storage location, attributed to the
Housekeeping department and a room.

### Billing (Accountant, Receptionist, Manager)

**Folios & Billing** (`/hotel/billing`) lists folios. Open one (`/hotel/billing/<folioId>`) to see the
immutable ledger: room charges per night, credits, payments, refunds, and the balance due.

- **Post Folio Charge or Credit**: fees, service charges, room charge credits, discounts. Credits reference
  the charge they offset. Nothing is ever edited or deleted.
- **Record Payment**: Cash, Card Terminal, or Bank Transfer post immediately. Simulated Online lets you pick
  "Approve immediately" or "Decline payment", and async results are polled. Each submission carries an
  idempotency key, so double-clicks do not double-charge.
- **Issue Refund** (`billing.refund` permission): against a captured payment, up to the remaining
  refundable amount.
- **Invoices**: issuing one creates a numbered snapshot of the folio (`INV-000001`, per property). Issued
  invoices are listed on the folio. Receipts (`RCT-000001`) are issued
  automatically for every successful payment and refund.

### Stock (Housekeeping, Manager)

**Stock & Suppliers** (`/hotel/inventory`):

1. **Add Supplier** and **Add Material**: SKU, category, base unit, reorder threshold. Storage locations and
   departments are per property.
2. **Record Stock Movement**:
   - **Receipt**: into a location, with optional supplier, unit cost, lot, and expiry.
   - **Consumption**: from a location, with optional department and room.
   - **Transfer**: between two locations.
   - **Adjustment**: a positive or negative correction. Reason required.
   - **Waste**: reason required.

   A movement that would take a location below zero is rejected.
3. Balances show on-hand quantity per location. When a movement takes the property total below the reorder
   threshold, a **Low Stock** alert appears and a notification is queued for the property contact email.

### Reports (anyone with `reports.read`)

**Reports** (`/hotel/reports`) shows a date range (at most 366 days) with daily, weekly, or monthly
buckets. The API accepts the exclusive `end` (preferred) or the legacy inclusive `to`; every response states
its `calculation` (basis, version, status, date basis, and KPI definitions). `calculation=stay_night` is a
preview pending finance sign-off that attributes revenue to realized stay nights; the default `legacy` basis
is unchanged. The report shows occupied, sellable, and out-of-service room nights, and occupancy. With `reports.financial` you also
see lodging revenue, fees, tax, payments, refunds, ADR, and RevPAR. Definitions are in
[ADR 0007](adr/0007-poc-policy-defaults.md). ADR counts only checked-in and checked-out stays, and RevPAR
excludes blocked rooms from sellable nights.

### Operating policies (Owner publishes; Manager drafts)

Each property starts on the **legacy policy**: the POC defaults (tax at the property rate, free cancellation,
first night retained on a no-show after the property's no-show cutoff, `INV-000001` invoice numbers).
Changed rules take effect only after operator sign-off (see [operating policies](policies/operating-policies.md)):

1. A user with `policies.write` creates a draft from the current version, edits it, and previews it on a
   representative booking. If someone else saved the draft meanwhile, the API answers `STALE_REVISION`:
   reload and reapply the edits.
2. A user with `policies.publish` publishes it with a reason, the sign-off reference, and an effective date
   (property-local midnight) or time (UTC). It cannot take effect in the past or before an existing version.
3. **Activation** is a separate per-property switch. While it is off, new bookings keep using the legacy
   policy; switching it off again affects only new bookings.

Bookings keep the terms they were quoted. Before cancelling or recording a no-show, staff can check the
assessment (cutoff, fee, rooms released, estimated balance). Waiving or reducing a fee, or recording a
no-show early on the arrival date, needs `reservations.policy_override` and a reason. Deposits are never
refunded automatically: refund any credit balance from the folio.

### Administration (Owner)

- **Staff & Permissions** (`/hotel/staff`): create staff (email, password, roles, assigned properties), edit
  or disable them, and edit roles. Roles are bundles of permission codes.
- **Branding & Settings** (`/hotel/settings`): business name, support email, brand color, logo, and invoice
  footer. Branding appears on the public booking page.

---

## Guest booking portal (`/book`, `/lookup`)

### Book a stay

1. Go to `/book`, enter a property slug (for example `harbor-grand`), or open `/book/harbor-grand`
   directly.
2. Choose arrival and departure dates and the number of adults and children. The page lists available room
   types with a nightly breakdown and totals in the property currency. Same-day bookings close at the
   property's arrival cutoff (default 22:00 local time).
3. Select rooms. The system places a **hold** that reserves specific rooms for the property's hold time
   (10 minutes by default), and a **countdown** is shown. If it runs out, search again.
4. Enter guest details (name, email, optional phone, additional guests, special requests) and choose a
   payment option:
   - **Pay at property**: the booking is confirmed and the balance is due at the hotel.
   - **Simulated card**, for testing: `sim_approve` captures instantly, `sim_async_approve` settles after a
     short wait (the page polls), `sim_async_decline` processes and then declines, and `sim_decline` fails
     immediately. A declined payment leaves the booking confirmed and unpaid. If the payment is still
     processing when polling stops, the booking is confirmed and you can check the payment state later in
     Reservation Lookup.
5. The confirmation shows the **booking reference** (for example `HB-XXXX-XXXX-XXXX`), the stay, the total,
   and the payment state. Keep the reference. **Open Reservation Lookup** carries the reference and email to
   the lookup page through session storage, not the URL.

### Look up a booking

Go to `/lookup` and enter the booking reference and the email used at checkout. You see the property, dates,
rooms, reservation and payment state, total, and balance due. For privacy, the guest name is shown as first
name and last initial. A wrong combination shows "not found", and repeated attempts are rate-limited. To
change or cancel a booking, contact the hotel.
