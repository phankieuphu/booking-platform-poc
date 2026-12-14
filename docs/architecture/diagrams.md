# Architecture diagrams

These nine diagrams describe the hotel booking SaaS POC as it is built in this repository. Every element
comes from the code: `backend/` (Go/Gin modular monolith), `backend/migrations/` (schema), `web/` (Next.js
portals), `api/openapi.yaml` (contract), `docker-compose.yml` (local topology), `infra/terraform/` (AWS),
and `.github/workflows/` (CI/CD).

Related documents: [data dictionary](../data-dictionary.md), [ADRs](../adr/README.md),
[security](../security.md), [scaling](../scaling.md).

---

## 1. System context

Three kinds of people use the system. Platform administrators manage the tenant directory. Hotel staff run
day-to-day operations for one tenant (a hotel business) and the properties they are assigned to. Guests
search and book anonymously and can later look up a booking. The payment gateway is replaced by an
in-process simulator with its own ledger table (`simulator_operations`), and outbound email is replaced by
rows in the `notifications` table, which the worker writes.

```mermaid
flowchart LR
    admin["Platform administrator"]
    staff["Hotel staff: owner, manager, receptionist, housekeeping, accountant"]
    guest["Guest, anonymous"]

    subgraph sys["Hotel booking SaaS"]
        portal["Web portals: /platform, /hotel, /book and /lookup"]
        api["REST API /api/v1"]
    end

    psp["Payment provider port, simulated in POC"]
    mail["Email delivery, stood in by the notifications table"]

    admin -->|"audited tenant directory, platform settings"| portal
    staff -->|"properties, rooms, reservations, stays, billing, stock, reports"| portal
    guest -->|"availability, hold, checkout, reservation lookup"| portal
    portal -->|"HTTPS JSON, same-origin proxy"| api
    api -->|"capture and refund, idempotent on operation id"| psp
    api -->|"booking, cancellation, receipt, low-stock events"| mail
```

## 2. Containers

The backend builds one image with four binaries (`backend/Dockerfile`, `cmd/...`): `api`, `worker`,
`migrate`, and `seed`. The `api` and `worker` processes share the same modules and talk to PostgreSQL as the
non-owner `hotel_app` role. The API also opens a second pool as `hotel_platform` for platform-admin routes.
Only `migrate` connects as the schema owner, `hotel_migrator`. Redis is optional: if it is missing or failing,
every cache call becomes a no-op, and rate limiting falls back to an in-process counter
(`internal/platform/cache`). The Next.js app rewrites `/api/v1/*` to `API_INTERNAL_ORIGIN`
(`web/next.config.ts`), so the browser only ever talks to one origin.

```mermaid
flowchart TB
    browser["Browser"]

    subgraph webc["web container: Next.js 15 standalone, port 3000"]
        groups["Route groups: platform, hotel, customer"]
        rewrite["Rewrite /api/v1/* to API_INTERNAL_ORIGIN"]
    end

    subgraph apic["api container: Go Gin, port 8080"]
        mw["Middleware: request id, recovery, logger, security headers, session auth, CSRF, property scope"]
        mods["Modules: access, property, booking, billing, materials, reporting"]
    end

    subgraph wrk["worker container, no ingress"]
        loop["Outbox poller, payment reconciliation, hold sweep every 30 s"]
    end

    jobs["One-shot jobs: migrate up, seed"]
    pg[("PostgreSQL 17: authoritative data, RLS")]
    redis[("Redis 7: availability cache, hold mirror, rate limits")]

    browser --> groups
    groups --> rewrite
    rewrite -->|"HTTP"| mw
    mw --> mods
    mods -->|"hotel_app pool"| pg
    mods -->|"hotel_platform pool, platform routes only"| pg
    mods -.->|"optional, circuit breaker"| redis
    loop -->|"hotel_app pool"| pg
    loop -.->|"optional"| redis
    jobs -->|"hotel_migrator for migrate, hotel_app and hotel_platform for seed"| pg
```

## 3. AWS deployment

This is the topology defined in `infra/terraform/` (root `main.tf` plus `modules/network`, `security`,
`alb`, `ecs`, `database`, `cache`, `secrets`, `ecr`, `observability`, and `github_oidc`), with one stack
per environment (`environments/dev|staging|prod`). The VPC spans two AZs, with public subnets (ALB, NAT)
and private subnets (ECS tasks, RDS, ElastiCache). Egress uses a NAT per AZ, a single NAT, or VPC endpoints
only, depending on `nat_strategy`. ECS services use rolling deploys with the deployment circuit breaker
(automatic rollback). The ALB terminates TLS with an ACM certificate (policy
`ELBSecurityPolicy-TLS13-1-2-2021-06`) and redirects HTTP to HTTPS. It routes `/api/*` and `/healthz` to the
api target group, and everything else to the web target group. `/readyz` exposes outbox counts, so it is not
publicly routed. The api target-group health check calls it directly on each task.
The web tier reaches the API through **ECS Service Connect** at `http://api:8080`, which matches the
`API_INTERNAL_ORIGIN` build argument. The worker, migrate, and db-bootstrap tasks have no inbound rules.
Each workload has its own execution role and can read only its own Secrets Manager entries. Database URLs use
`sslmode=require`, and Redis uses TLS in transit and an auth token. Logs go to one CloudWatch log group per
workload. Alarms (ALB and target 5xx, unhealthy targets, RDS CPU, connections, storage, Redis memory, worker
running count, outbox backlog and dead placeholders) publish to SNS.

```mermaid
flowchart TB
    user["Users"]
    gha["GitHub Actions deploy workflow, OIDC role scoped to the GitHub environment"]

    subgraph aws["AWS account, one region, per environment"]
        acm["ACM certificate, Route 53 record"]
        ecr["ECR: backend and web repositories, immutable tags"]
        sm["Secrets Manager: app, platform, migration DB URLs, Redis URL, role passwords, RDS master"]
        cw["CloudWatch Logs per workload, alarms to SNS"]

        subgraph vpc["VPC across 2 AZs"]
            subgraph pub["Public subnets"]
                alb["ALB: 80 redirects to 443, TLS 1.3 policy"]
                nat["NAT gateway: per AZ or single, per nat_strategy"]
            end
            subgraph priv["Private subnets"]
                websvc["ECS Fargate service: web, port 3000"]
                apisvc["ECS Fargate service: api, port 8080, Service Connect name api"]
                wsvc["ECS Fargate service: worker, no ingress"]
                mig["One-off tasks: migrate up, db-bootstrap"]
                rds[("RDS PostgreSQL 17, Multi-AZ in prod")]
                ec[("ElastiCache Redis, TLS and auth token")]
                vpce["VPC endpoints when nat_strategy is vpc_endpoints: ECR, Secrets Manager, Logs, S3"]
            end
        end
    end

    user -->|"HTTPS"| alb
    acm -.-> alb
    alb -->|"/api/*, /healthz"| apisvc
    alb -.->|"health check /readyz on task"| apisvc
    alb -->|"default"| websvc
    websvc -->|"Service Connect http://api:8080"| apisvc
    apisvc -->|"hotel_app and hotel_platform, sslmode=require"| rds
    wsvc -->|"hotel_app"| rds
    mig -->|"hotel_migrator, or RDS master for bootstrap"| rds
    apisvc -.-> ec
    wsvc -.-> ec
    sm -.->|"per-workload execution role"| apisvc
    sm -.-> wsvc
    sm -.-> mig
    apisvc --> cw
    wsvc --> cw
    websvc --> cw
    priv -.-> vpce
    priv -.->|"egress"| nat
    gha -->|"push images tagged with git sha"| ecr
    gha -->|"run migrate task, update services"| priv
    ecr -.->|"pull"| priv
```

## 4. Database ERD

These are the main tables and key columns from `backend/migrations/0002` through `0007`. Every tenant-owned
table carries `tenant_id`, and property-owned tables also carry `property_id`. Foreign keys are composite,
for example `(tenant_id, property_id, room_id)` references `rooms(tenant_id, property_id, id)`, so a row cannot
point at another tenant's or another property's record. The full column list is in the
[data dictionary](../data-dictionary.md).

```mermaid
erDiagram
    tenants ||--o{ memberships : "has"
    identities ||--o{ memberships : "joins"
    identities ||--o{ sessions : "authenticates"
    tenants ||--o{ roles : "defines"
    roles ||--o{ role_permissions : "grants"
    permissions ||--o{ role_permissions : "granted as"
    memberships ||--o{ membership_roles : "holds"
    roles ||--o{ membership_roles : "assigned"
    memberships ||--o{ property_assignments : "assigned to"
    tenants ||--o{ properties : "owns"
    properties ||--o{ property_assignments : "staffed by"
    properties ||--o{ room_types : "offers"
    properties ||--o{ buildings : "has"
    buildings ||--o{ floors : "has"
    room_types ||--o{ rooms : "classifies"
    floors |o--o{ rooms : "locates"
    room_types ||--o{ rate_plans : "priced by"
    properties ||--o{ seasonal_rules : "adjusts"
    rooms ||--o{ room_blocks : "blocked by"
    tenants ||--o{ guests : "knows"
    properties ||--o{ holds : "holds"
    holds |o--o| reservations : "converts to"
    guests ||--o{ reservations : "primary guest"
    reservations ||--o{ reservation_lines : "contains"
    reservations ||--o{ reservation_guests : "lists"
    reservation_lines ||--o{ nightly_prices : "priced per night"
    rooms ||--o{ room_allocations : "allocated"
    holds |o--o{ room_allocations : "provisional"
    reservation_lines |o--o{ room_allocations : "segments"
    reservations ||--o| folios : "billed on"
    folios ||--o{ folio_entries : "posts"
    folios ||--o{ payment_operations : "collects"
    payment_operations |o--o| folio_entries : "posts once"
    payment_operations ||--o| receipts : "evidenced by"
    folios ||--o{ invoices : "issues"
    invoices ||--o{ invoice_lines : "snapshots"
    tenants ||--o{ materials : "catalogues"
    properties ||--o{ storage_locations : "stores in"
    materials ||--o{ stock_balances : "balance"
    storage_locations ||--o{ stock_balances : "at"
    materials ||--o{ stock_movements : "ledger"
    materials ||--o{ stock_thresholds : "reorder at"
    tenants ||--o{ outbox_events : "emits"
    outbox_events ||--o{ processed_events : "handled"
    outbox_events ||--o{ notifications : "produces"

    tenants {
        uuid id PK
        text slug UK
        text status "active or suspended"
        jsonb branding
    }
    identities {
        uuid id PK
        text email_normalized UK
        text password_hash "bcrypt"
        boolean is_platform_admin
    }
    sessions {
        uuid id PK
        bytea token_hash UK "sha256 of bearer or cookie token"
        uuid tenant_id FK "null for platform sessions"
        text kind "staff or platform"
        text csrf_token
        timestamptz expires_at
    }
    memberships {
        uuid tenant_id FK
        uuid id PK
        uuid identity_id FK
        text status
    }
    roles {
        uuid tenant_id FK
        uuid id PK
        text name
        boolean is_system
    }
    role_permissions {
        uuid tenant_id FK
        uuid role_id PK
        text permission_code PK
    }
    permissions {
        text code PK
    }
    membership_roles {
        uuid membership_id PK
        uuid role_id PK
    }
    property_assignments {
        uuid membership_id PK
        uuid property_id PK
    }
    properties {
        uuid tenant_id FK
        uuid id PK
        text slug UK
        text status "draft published archived"
        text timezone
        text currency "ISO 4217"
        integer hold_minutes "default 10"
        integer tax_rate_bps "default 0"
    }
    buildings {
        uuid id PK
        uuid property_id FK
        text code
    }
    floors {
        uuid id PK
        uuid building_id FK
        integer level
    }
    room_types {
        uuid id PK
        uuid property_id FK
        text code
        integer max_occupancy
        bigint base_rate_minor
    }
    rooms {
        uuid id PK
        uuid property_id FK
        uuid room_type_id FK
        uuid floor_id FK
        text number
        text housekeeping_status
        boolean is_active
    }
    room_blocks {
        uuid id PK
        uuid room_id FK
        text kind "maintenance or out_of_service"
        daterange during "EXCLUDE no overlap"
    }
    rate_plans {
        uuid id PK
        uuid room_type_id FK
        bigint nightly_rate_minor
        boolean is_public
    }
    seasonal_rules {
        uuid id PK
        daterange during
        text adjustment_kind
        bigint adjustment_value
    }
    guests {
        uuid tenant_id FK
        uuid id PK
        uuid created_property_id FK
        text email_normalized
    }
    holds {
        uuid id PK
        bytea token_hash UK
        text status "active consumed expired released"
        jsonb quote "immutable"
        timestamptz expires_at
    }
    reservations {
        uuid id PK
        text booking_reference UK
        text status
        text payment_status
        date arrival
        date departure
        bigint grand_total_minor
        integer version
    }
    reservation_lines {
        uuid id PK
        uuid reservation_id FK
        integer line_no
        uuid room_type_id FK
    }
    reservation_guests {
        uuid reservation_id PK
        uuid guest_id PK
        boolean is_primary
    }
    room_allocations {
        uuid id PK
        uuid room_id FK
        uuid hold_id FK
        uuid reservation_id FK
        daterange stay "EXCLUDE room and stay overlap"
        text status "held confirmed in_house completed released"
    }
    nightly_prices {
        uuid id PK
        uuid reservation_line_id FK
        date night
        integer revision
        bigint rate_minor
        timestamptz superseded_at
    }
    folios {
        uuid id PK
        uuid reservation_id UK
        text currency
    }
    folio_entries {
        uuid id PK
        uuid folio_id FK
        text entry_type "charge credit payment refund"
        text category
        uuid payment_operation_id UK
        bigint amount_minor
        date business_date
    }
    payment_operations {
        uuid id PK
        uuid folio_id FK
        text kind "capture or refund"
        text status "pending succeeded failed"
        text provider_operation_id UK
        uuid original_payment_id FK
        bigint amount_minor
    }
    receipts {
        uuid id PK
        text receipt_number "RCT-nnnnnn per property"
        uuid payment_operation_id UK
    }
    invoices {
        uuid id PK
        text invoice_number "INV-nnnnnn per property"
        bigint total_minor
        bigint balance_minor
    }
    invoice_lines {
        uuid invoice_id PK
        integer line_no PK
        uuid entry_id FK
    }
    materials {
        uuid tenant_id FK
        uuid id PK
        text sku
        integer decimal_places
    }
    storage_locations {
        uuid id PK
        uuid property_id FK
        text code
    }
    stock_balances {
        uuid id PK
        uuid location_id FK
        uuid material_id FK
        uuid lot_id FK
        numeric quantity "CHECK quantity >= 0"
    }
    stock_movements {
        uuid id PK
        uuid movement_group_id
        text movement_type
        numeric quantity
        smallint direction
        numeric balance_after
        date business_date
    }
    stock_thresholds {
        uuid property_id PK
        uuid material_id PK
        numeric min_quantity
    }
    outbox_events {
        uuid id PK
        uuid tenant_id FK
        text event_type
        text status "pending processing done dead"
        integer attempts
        timestamptz available_at
    }
    processed_events {
        uuid event_id PK
        text handler PK
    }
    notifications {
        uuid id PK
        uuid event_id
        text kind
        text recipient
    }
```

## 5. Multi-tenancy

Tenant isolation is enforced in the database, not only in handlers.

- **Roles** (`backend/scripts/db-init.sql`). `hotel_migrator` owns the schema and runs migrations. Running
  services never use it. `hotel_app` is the runtime role for the API and worker. It is not an owner and is
  created `NOBYPASSRLS`, so RLS always applies to it. `hotel_platform` is used only by the API's platform-admin
  routes. It is also `NOBYPASSRLS` and sees tenant data only through explicit `platform_read` policies, which
  exist on `tenants`, `memberships`, `properties`, `rooms`, and `audit_events`.
- **Tenant context per transaction** (`internal/platform/db/db.go`). `InTenant` starts a READ COMMITTED
  transaction and runs `set_config('app.tenant_id', ..., true)` and `set_config('app.identity_id', ..., true)`.
  The `true` argument makes the setting transaction-local, so a pooled connection never carries one tenant's
  context into the next transaction. The SQL functions `app_current_tenant()` and `app_current_identity()`
  read these settings.
- **Default-deny policies** (`app_enable_tenant_rls` in `0001_foundation`). Each tenant table gets
  `USING (tenant_id = app_current_tenant()) WITH CHECK (tenant_id = app_current_tenant())`. When no context is
  set, nothing matches.
- **Anonymous entry points** are `SECURITY DEFINER` resolvers that return only identifiers:
  `app_resolve_public_property`, `app_resolve_booking_reference`, `app_resolve_payment_operation`,
  `app_claim_outbox_events`, and `app_active_tenant_ids`. All later reads run inside a tenant-scoped
  transaction.

```mermaid
flowchart TB
    subgraph roles["PostgreSQL login roles"]
        migr["hotel_migrator: schema owner, runs migrations only"]
        app["hotel_app: runtime for api and worker, NOBYPASSRLS"]
        plat["hotel_platform: platform admin routes, NOBYPASSRLS, explicit platform_read policies"]
    end

    req["Staff request with session cookie or bearer token"]
    authn["Auth.Staff: load session, check CSRF, LoadPrincipal from memberships, roles, assignments"]
    scope["PropertyScope: 404 unless assigned or holding properties.all"]
    perm["Require permission code: 403 if missing"]
    tx["db.InTenant: BEGIN, then set_config app.tenant_id and app.identity_id with is_local true"]
    rls["RLS policy tenant_isolation: tenant_id = app_current_tenant"]
    fk["Composite FKs: tenant_id, property_id, id"]
    commit["COMMIT: context discarded with the transaction"]

    req --> authn --> scope --> perm --> tx --> rls --> fk --> commit
    app -.-> tx
    plat -.->|"InPlatform: read-only directory and audit queries"| rls
    migr -.->|"DDL only"| fk
```

```mermaid
sequenceDiagram
    autonumber
    participant H as Handler
    participant DB as db.InTenant
    participant PG as PostgreSQL, hotel_app role
    H->>DB: InTenant with tenant id and identity id
    DB->>PG: BEGIN ISOLATION LEVEL READ COMMITTED
    DB->>PG: SELECT set_config app.tenant_id, set_config app.identity_id, is_local true
    H->>PG: SELECT or INSERT on tenant tables
    PG-->>H: only rows where tenant_id matches the context
    H->>PG: INSERT with a foreign tenant_id
    PG-->>H: rejected by WITH CHECK policy
    DB->>PG: COMMIT, settings vanish
    Note over DB,PG: Serialization failures and deadlocks are retried up to 3 times
```

## 6. Booking

### 6a. Reservation workflow

A public booking starts with a hold. `POST /public/properties/{slug}/holds` prices the stay, locks candidate
rooms, assigns physical rooms, and inserts `room_allocations` with status `held`, along with an immutable
quote. The hold expires after the property's `hold_minutes` (default 10). Checkout
(`POST /public/properties/{slug}/bookings`) turns the held allocations into `confirmed` and creates the
reservation, folio, nightly charges, and the `booking.confirmed` outbox event, all in one transaction. Staff
bookings (`POST /properties/{id}/reservations`) skip the hold and allocate rooms directly. The stay
operations each have their own endpoint and are guarded by `stay.go`.

```mermaid
flowchart TD
    search["Search availability: GET public availability"]
    hold["Create hold: lock rooms FOR UPDATE, assign physical rooms, allocations held"]
    expired{"Hold expired or released?"}
    release["Allocations released, reason hold_expired, by checkout, hold creation, or worker sweep"]
    checkout["Checkout with Idempotency-Key: hold row FOR UPDATE, new guest profile, reservation confirmed"]
    staffnew["Staff create reservation: allocate rooms directly as confirmed"]
    confirmed["Reservation confirmed, allocations confirmed, room nights posted to folio"]
    pay{"Payment option"}
    sim["Simulated card capture, 201 or 202"]
    pap["Pay at property"]
    checkin["Check-in: from arrival date, room must be clean or inspected unless allowUnreadyRoom"]
    inhouse["checked_in, allocations in_house"]
    transfer["Transfer: end current segment, open new segment in target room"]
    checkout2["Check-out: allocations completed, room set to cleaning, early departure credits remaining nights"]
    out["checked_out"]
    cancel["Cancel: only while confirmed, release allocations, credit all nights, reservation.cancelled event"]
    cancelled["cancelled"]
    noshow["No-show: after property-local no-show cutoff on arrival day, keep first night, credit the rest"]
    ns["no_show"]

    search --> hold --> expired
    expired -->|"yes"| release
    expired -->|"no"| checkout
    checkout --> confirmed
    staffnew --> confirmed
    confirmed --> pay
    pay --> sim
    pay --> pap
    confirmed --> checkin --> inhouse
    confirmed --> transfer
    inhouse --> transfer
    transfer --> inhouse
    inhouse --> checkout2 --> out
    confirmed --> cancel --> cancelled
    confirmed --> noshow --> ns
```

```mermaid
stateDiagram-v2
    [*] --> confirmed : checkout or staff create
    confirmed --> checked_in : check-in
    confirmed --> cancelled : cancel
    confirmed --> no_show : no-show after cutoff
    confirmed --> confirmed : transfer or date change
    checked_in --> checked_in : transfer or extend departure
    checked_in --> checked_out : check-out
    cancelled --> [*]
    no_show --> [*]
    checked_out --> [*]
```

### 6b. Public checkout with hold and simulated payment

```mermaid
sequenceDiagram
    autonumber
    actor G as Guest browser
    participant W as Next.js customer portal
    participant A as API booking module
    participant P as PostgreSQL
    participant B as Billing Payments
    participant S as Simulator provider
    participant R as Redis
    participant K as Worker

    G->>W: choose dates, party, room types
    W->>A: GET /public/properties/slug/availability
    A->>R: read versioned availability cache
    A->>P: AvailableCounts when cache misses
    A-->>W: room types, nightly breakdown, totals
    G->>W: select rooms
    W->>A: POST /public/properties/slug/holds
    A->>P: app_resolve_public_property, then BEGIN tenant tx
    A->>P: ExpireHolds for the property
    A->>P: SELECT rooms FOR UPDATE ordered by id
    A->>P: INSERT holds with quote, INSERT room_allocations held
    P-->>A: EXCLUDE constraint guards overlap
    A->>R: bump avail version, mirror hold expiry
    A-->>W: 201 holdToken, expiresAt, quote
    W-->>G: countdown timer and guest form
    G->>W: guest details and payment choice
    W->>A: POST /public/properties/slug/bookings with Idempotency-Key
    A->>P: idempotency.Begin with request fingerprint
    A->>P: SELECT hold by token hash FOR UPDATE, check active and not expired
    A->>P: INSERT new guest, reservation, lines, nightly_prices
    A->>P: UPDATE allocations held to confirmed, hold consumed
    A->>P: INSERT folio, room charges, outbox booking.confirmed
    A->>B: RequestCapture simulated_online, status pending
    B->>P: INSERT payment_operations, outbox payment.capture_requested
    A->>P: idempotency.Complete, COMMIT
    A->>B: Process inline, best effort
    B->>S: Capture with provider operation id
    alt sim_approve
        S-->>B: succeeded
        B->>P: lock operation and folio, post payment entry, receipt, payment_status
        A-->>W: 201 reservation confirmed, payment paid
    else sim_async_approve or sim_timeout
        S-->>B: processing or transient error
        A-->>W: 202 with statusUrl
        K->>P: claim payment.capture_requested event
        K->>B: Process again, idempotent
        B->>S: Capture same operation id
        S-->>B: succeeded
        W->>A: poll GET /public/payment-operations/id
        A-->>W: succeeded
    else sim_async_decline
        S-->>B: processing first
        A-->>W: 202 with statusUrl
        K->>B: Process again, provider now declines
        B->>P: operation failed, reservation stays confirmed and unpaid
        W->>A: poll GET /public/payment-operations/id
        A-->>W: failed with card_declined problem
    else sim_decline
        S-->>B: declined card_declined
        B->>P: operation failed, reservation stays confirmed and unpaid
        A-->>W: 201 with paymentState failed
    end
    K->>P: booking.confirmed handler writes notifications row
```

## 7. Payments

Payment operations (`payment_operations`) are separate from the reservation lifecycle. A failed card does
not cancel a reservation, and cancelling a reservation does not refund money; refunds are a separate
operation. Manual tenders (`cash`, `card_terminal`, `bank_transfer`) succeed immediately in the same
transaction. `simulated_online` operations start `pending` and are completed by `Payments.Process`, which
the API calls inline and the worker calls from the outbox. `reservations.payment_status` is derived from
folio totals by `billing.PaymentStatus` after every posting.

```mermaid
stateDiagram-v2
    state "Payment operation" as op {
        [*] --> pending : simulated_online requested
        [*] --> succeeded : manual tender posted immediately
        pending --> succeeded : provider succeeded, entry and receipt posted once
        pending --> failed : provider declined
        pending --> pending : provider unavailable or processing, retried by worker
        succeeded --> [*]
        failed --> [*]
    }
    state "Reservation payment_status, derived" as ps {
        [*] --> unpaid
        unpaid --> partially_paid : net paid below amount due
        unpaid --> paid : net paid covers amount due
        partially_paid --> paid
        paid --> refunded : net paid back to zero after refunds
        partially_paid --> refunded
    }
```

```mermaid
flowchart TD
    req["POST folios/id/payments or payments/id/refunds or public bookings, Idempotency-Key header required"]
    fp["Fingerprint = sha256 of canonical JSON: property id, path ids, validated body"]
    begin["INSERT idempotency_records placeholder ON CONFLICT tenant, scope, key DO NOTHING"]
    claimed{"Row inserted?"}
    wait["Concurrent duplicate blocks on unique index until first tx commits"]
    same{"Stored fingerprint equals request fingerprint?"}
    replay["Replay: return stored resource id and status"]
    conflict["409 IDEMPOTENCY_KEY_REUSED"]
    work["Do the work in the same tx: lock folio FOR UPDATE, insert payment_operations with provider_operation_id op_uuid"]
    refundcap["Refund only: lock original capture FOR UPDATE, cap pending plus succeeded refunds at captured amount"]
    complete["idempotency.Complete: store status, resource type, resource id, then COMMIT"]
    process["Process: provider call outside any DB tx, keyed by provider_operation_id"]
    lock["Lock operation row FOR UPDATE, skip if no longer pending"]
    post["Post folio_entries once: UNIQUE payment_operation_id, receipt, payment_status refresh, receipt.issued event"]

    req --> fp --> begin --> claimed
    claimed -->|"no"| wait --> same
    claimed -->|"yes"| work
    same -->|"yes"| replay
    same -->|"no"| conflict
    work --> refundcap --> complete --> process --> lock --> post
```

## 8. Material inventory

The API accepts five movement types: `receipt`, `consumption`, `transfer`, `adjustment`, and `waste`.
`PlanMovement` (`materials/rules.go`) maps them to ledger rows. A transfer becomes two rows,
`transfer_out` and `transfer_in`, that share a `movement_group_id`. An adjustment becomes `adjustment_in` or
`adjustment_out` depending on its sign. Quantities are exact decimals (`big.Rat`, `numeric(20,6)`), and the
scale is bounded by the material's `decimal_places`. Concurrent movements of one material at one property are
serialized, first by a transaction advisory lock and then by locking that material's balance rows in id order.
A `stock.low` outbox event is enqueued only when the property-wide total crosses from at or above the reorder
threshold to below it.

```mermaid
flowchart TD
    mv["POST properties/id/stock-movements"]
    plan["PlanMovement: receipt to +1, consumption to -1, waste to -1 with reason, transfer to -1 and +1, adjustment to +1 or -1 with reason"]
    validate["Validate locations, department, room, supplier belong to the property, resolve lot"]
    adv["pg_advisory_xact_lock on property id and material id"]
    ensure["INSERT stock_balances rows for touched locations ON CONFLICT DO NOTHING"]
    lockb["SELECT all balances of the material at the property ORDER BY id FOR UPDATE"]
    apply{"New balance below zero?"}
    insuff["409 INSUFFICIENT_STOCK, tx rolls back"]
    write["UPDATE stock_balances, INSERT stock_movements with balance_after, business_date"]
    thr{"Property total crosses below threshold?"}
    evt["outbox stock.low with quantity and threshold"]
    audit["audit_events stock.movement_recorded, COMMIT"]
    worker["Worker: processed_events guard, notifications row to property contact email"]
    alerts["GET low-stock-alerts: live query of balances below stock_thresholds"]

    mv --> plan --> validate --> adv --> ensure --> lockb --> apply
    apply -->|"yes"| insuff
    apply -->|"no"| write --> thr
    thr -->|"yes"| evt --> audit
    thr -->|"no"| audit
    audit -.-> worker
    audit -.-> alerts
```

## 9. CI/CD pipeline

There are two workflows in `.github/workflows/`.

- **`ci.yml`** runs on every pull request and on pushes to `main`:
  - `backend`: Postgres 17 and Redis 7 service containers, roles created with `scripts/db-init.sql`, then
    `gofmt`, `go vet`, and `go test -race`.
  - `web`: lint, typecheck, vitest, `check:api` contract drift, and `next build`.
  - `openapi`: Redocly lint.
  - `terraform`: `fmt -check` and `validate`.
  - `e2e`, after backend and web: Compose stack, seed, then Playwright.
  - `images`, on `main` only, after everything else passes: pushes backend and web images to GHCR, tagged
    with the git SHA.
- **`deploy.yml`** is a manual `workflow_dispatch` that targets `staging` or `production`. Production is
  allowed only from `main` and gated by GitHub environment protection rules. It assumes the
  environment-scoped AWS role through OIDC (`id-token: write`, no static keys). It builds and pushes to ECR
  if the SHA tag does not exist yet. It then registers new task definition revisions, changing only the
  image, and runs the **migrate** one-off task. If migration fails, the services are not updated.
  Migrations must be backward compatible (expand and contract) because old tasks keep serving. After that
  it updates api, then worker, then web, and waits for each to stabilize. It checks that no
  circuit-breaker rollback happened and runs a smoke check of `/` and `/healthz` through the ALB.
  (`/readyz` is not publicly routed; the target-group health check covers readiness.)

```mermaid
flowchart LR
    pr["Pull request or push to main"]
    subgraph ci["ci.yml"]
        be["backend: gofmt, go vet, go test -race with Postgres and Redis"]
        fe["web: lint, typecheck, vitest, check:api, next build"]
        oas["openapi: Redocly lint"]
        tf["terraform: fmt -check, validate"]
        e2e["e2e: Compose up, seed, Playwright"]
        img["images, main only: push to GHCR tagged with git sha"]
    end
    dispatch["Manual dispatch: staging or production"]
    subgraph cd["deploy.yml, GitHub environment approval"]
        oidc["Assume AWS role via OIDC"]
        push["Build and push to ECR if tag missing"]
        reg["Register task definition revisions with new image"]
        migrate["Run ECS one-off task: migrate up as hotel_migrator"]
        deploy["Update api, worker, web and wait for stable"]
        verify["Verify running revision, no circuit-breaker rollback"]
        smoke["Smoke check / and /healthz via ALB"]
    end
    stop["Stop: services untouched"]

    pr --> be
    pr --> fe
    pr --> oas
    pr --> tf
    be --> e2e
    fe --> e2e
    e2e --> img
    oas --> img
    tf --> img
    dispatch --> oidc --> push --> reg --> migrate
    migrate -->|"exit 0"| deploy --> verify --> smoke
    migrate -.->|"non-zero exit"| stop
```
