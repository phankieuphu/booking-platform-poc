# Security

This document covers the security model as implemented. The file references point at `backend/` unless
noted otherwise. Gaps and recommendations for production are listed at the end.

## Tenant isolation

- **Database-enforced.** Every tenant-owned table has default-deny RLS keyed by the transaction-local
  `app.tenant_id` (`migrations/0001_foundation.up.sql`, `internal/platform/db/db.go`). The runtime role
  `hotel_app` is `NOBYPASSRLS` and does not own the tables. Composite foreign keys such as
  `(tenant_id, property_id, id)` stop cross-tenant and cross-property references even inside a correct tenant
  context. See [ADR 0002](adr/0002-postgresql-rls-tenant-isolation.md) and the
  [data dictionary](data-dictionary.md).
- **No context leaks across pooled connections.** `set_config(..., true)` ends with the transaction.
  `Unscoped` transactions see no tenant rows at all.
- **Anonymous entry points** (public property, booking lookup, public payment status, worker claims) go through
  `SECURITY DEFINER` functions that return only identifiers. All reads then run under RLS in the resolved
  tenant.
- **Platform administrators** use a separate pool and role (`hotel_platform`). It can read only `tenants`,
  `memberships`, `properties`, `rooms`, `audit_events`, `identities`, `permissions`, and
  `platform_settings`, and it cannot read guests, reservations, folios, or stock. Every platform read and
  write is audited (`access/platform.go`: `platform.tenants.listed`, `platform.tenant.viewed`, and so on).
- **Existence is not revealed.** A property outside the caller's tenant, or one the caller is not assigned
  to, returns **404** (`auth.PropertyScope`). Reservation lookup gives the same 404 for an unknown reference
  and for a wrong email.

## Authorization model

- **Identity, membership, roles, permissions.** An identity can belong to several tenants. A membership
  holds roles, and a role is a bundle of permission codes (23 codes in `permissions`). Handlers check
  **codes, never role names** (`auth.Require`, `internal/auth/permissions.go`). The five system roles
  (Owner, Manager, Receptionist, Housekeeping, Accountant) are editable templates.
- **Property assignment** is separate from roles. Staff see only properties in `property_assignments`,
  unless they hold `properties.all`.
- **Resolved per request.** `Auth.Staff()` reloads membership status, tenant status, permissions, and
  assignments from the database on every request, so revocations and suspensions take effect immediately.
- **Status codes.** 401 when unauthenticated, 404 when outside scope, 403 when inside scope without the
  permission. Financial report fields are returned as `null` without `reports.financial`.
- **Sensitive commands are audited** in `audit_events` with actor, request ID, reason, and metadata, in the
  same transaction as the change.

## Sessions and credentials

- Passwords use bcrypt with cost 11 and a minimum length of 10. A dummy hash equalizes timing for unknown
  emails (`auth/password.go`).
- Session tokens are 32 random bytes. Only the SHA-256 is stored (`sessions.token_hash`). The default TTL is
  12 h (`SESSION_TTL`). Sign-out sets `revoked_at`. Staff and platform sessions are different kinds and
  are not interchangeable.
- Cookies: `hotel_session` is `HttpOnly` and `SameSite=Lax`, and `csrf_token` is readable by JavaScript.
  `Secure` is controlled by `COOKIE_SECURE` and **must be `true` in any TLS deployment**.
- Bearer tokens (`Authorization: Bearer`, used by the seed and API clients) are accepted. They are not sent
  automatically by browsers, so they are not subject to CSRF.
- Rate limits: login 20 per 15 min per IP and email, business registration 20 per hour per IP, reservation
  lookup 10 per minute per IP (`config.go`). Redis-backed, with an in-process fallback.

## CSRF

Double-submit token. Each session row has a random `csrf_token`, which is also set as the readable
`csrf_token` cookie. For cookie-authenticated requests, every non-GET/HEAD/OPTIONS method must send
`X-CSRF-Token`, and the value is compared in constant time with the session's token (`checkCSRF`). The web
client adds the header automatically (`web/src/lib/api/client.ts`). `SameSite=Lax` adds defense in depth.
Public endpoints do not use sessions. They are protected by unguessable tokens (hold tokens, 60-bit booking
references), required idempotency keys, and rate limits.

## Secrets

- Credentials come from environment variables only (`internal/platform/config`). Nothing is baked into
  images. `docker-compose.yml` contains **development-only** passwords.
- There are three database credentials with least privilege. The api gets the `hotel_app` and
  `hotel_platform` URLs, the worker only `hotel_app`, and the migrate job only `hotel_migrator`. This holds in
  Compose and in AWS. In AWS (`infra/terraform/modules/ecs`, `secrets`) these are Secrets Manager entries
  with generated passwords, and **each workload's execution role can read only its own secrets**. The RDS
  master credential is used only by the one-off `db-bootstrap` task.
- Deploys use GitHub OIDC (`.github/workflows/deploy.yml`) with a role trusted only for the target GitHub
  environment. No long-lived cloud keys are stored. Production deploys require `main` and environment
  approval.
- Hold tokens and session tokens are stored hashed. Simulator tokens are test fixtures, not secrets.

## PII and logging policy

- PII lives in `identities` (email, name), `guests` (name, email, phone, nationality, document number),
  `notifications.recipient`, and `invoices.bill_to`.
- **Logs must not contain PII, tokens, or request bodies.** The access log (`httpx.Logger`) records the
  request ID, method, **route template** (`c.FullPath()`, not the raw path or query), status, duration, and
  size. Worker and payment logs use IDs only (event ID, operation ID, failure code). Logs are JSON
  (`slog`) to stdout, which goes to CloudWatch.
- Use IDs (reservation ID, booking reference only where needed) when correlating. Never log emails, phone
  numbers, document numbers, hold tokens, session or CSRF tokens, or passwords.
- Known exceptions to fix: `httpx` logs the raw `err` for unhandled errors, and a PostgreSQL error detail
  can echo column values. The seed command logs the platform admin email, which is acceptable only for demo
  data.
- Public lookup responses are minimized: first name and last initial, and no contact data.
- Booking reference and email never go in URLs. Checkout hands them to `/lookup` through one-shot
  `sessionStorage` (`web/src/lib/lookup-prefill.ts`), keeping them out of browser history, referrers, and
  URL-based telemetry. Lookup is a POST with a JSON body.
- Public checkout never merges into existing guest profiles, because email ownership is unverified
  ([ADR 0007](adr/0007-poc-policy-defaults.md)).

## Transport security (TLS)

- In AWS, TLS terminates at the ALB with an ACM certificate (policy `ELBSecurityPolicy-TLS13-1-2-2021-06`),
  and HTTP redirects to HTTPS. Traffic from the ALB to the tasks stays in private subnets. The api task sets
  `COOKIE_SECURE=true`.
- Database URLs generated by Terraform use `sslmode=require`. ElastiCache has TLS in transit and an auth
  token. Compose uses `sslmode=disable` for local development only. Consider `verify-full` with the RDS CA
  bundle.
- `/readyz` (outbox counts) is not routed by the ALB. Only the target-group health check reaches it.
- API responses set `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and
  `Cache-Control: no-store` (`httpx.SecurityHeaders`).

## Hardening backlog (not yet implemented)

1. **Client IP behind the ALB.** `server.go` calls `SetTrustedProxies(nil)`, so `c.ClientIP()` is the ALB
   address, and per-IP rate limits would then be shared by all users. Trust the VPC CIDR and read
   `X-Forwarded-For` before going live.
2. Add HSTS (as an ALB response header or in Next.js) and a Content Security Policy for the web app. The
   Swagger UI at `/api/v1/docs` loads assets from unpkg, so consider disabling it in production.
3. Redact or wrap database errors before logging them.
4. Add retention and purge jobs for `sessions`, `idempotency_records`, `outbox_events`, and
   `notifications`.
5. MFA for platform administrators, plus an allowlist or separate hostname for `/platform`.
6. Verified email flow before allowing guest profile linking or self-service changes.
