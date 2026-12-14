# ADR 0008: A single Next.js app with three route groups

## Status

Accepted (POC).

## Context

There are three audiences: platform administrators, hotel staff, and guests. They need different
navigation and layouts, but they share the design system, the API client, generated contract types, and
formatting helpers. Separate apps would triple build and deploy work for a POC.

## Decision

- One Next.js 15 app in `web/` (`output: "standalone"`), with App Router route groups:
  - `(platform)` under `/platform/*`: sign-in, tenants and tenant detail, properties, audit, settings.
  - `(hotel)` under `/hotel/*`: sign-in, register, dashboard, calendar, reservations and reservation
    detail, guests, properties, inventory, billing and folio detail, reports, staff, settings.
  - `(customer)` under `/book`, `/book/[slug]`, `/lookup`.
- Each group has its own `layout.tsx` (portal shell, navigation, session guard). Hotel navigation items are
  shown according to the permission codes in the session (`hasAnyPermission`). Navigation is a usability
  aid only. The API enforces authorization.
- Shared code lives in `src/components/ui`, `src/components/shared`, and `src/lib/api`. `client.ts` sends
  `credentials: "include"`, the `X-CSRF-Token` header from the `csrf_token` cookie, and `Idempotency-Key`
  when the caller supplies one. `openapi.generated.ts` is generated from `api/openapi.yaml`, and
  `contract-compat.ts` asserts that the portal types and the contract stay compatible.
- `next.config.ts` rewrites `/api/v1/*` to `API_INTERNAL_ORIGIN`. The browser sees one origin, so cookies
  are first-party and no CORS configuration is needed.

## Alternatives considered

- **Three separate apps.** Independent deploys and smaller bundles, but triple the configuration and
  duplicated shared code. Rejected for the POC.
- **Subdomains per portal.** Cleaner separation of cookies. This is a future option once custom tenant
  domains are needed.
- **SPA plus a separate static host.** Loses server rendering and the same-origin rewrite.

## Consequences

- One image and one ECS service for the web tier.
- The portals share an origin, and therefore a cookie jar. Staff and platform sessions use the same
  `hotel_session` cookie name, so signing into one portal replaces the other session in that browser.
- Rewrites are resolved at build time, so `API_INTERNAL_ORIGIN` is a build argument (`web/Dockerfile`).
  CI builds the web image with `http://api:8080`. That name resolves to the api through Compose locally and
  through ECS Service Connect in AWS. In AWS the ALB also routes `/api/*` straight to the api target group,
  so browser API calls usually skip the Next.js hop ([ADR 0009](0009-aws-ecs-fargate-topology.md)).
