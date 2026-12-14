# booking-platform-poc

Multi-tenant hotel management and booking SaaS proof of concept.

Work happens on feature branches and lands on `main` through pull requests.

## Run the full stack

```sh
docker compose up --build   # postgres, redis, migrate, seed, api, worker, web
# Portals: http://localhost:3000  (hotel: /hotel/sign-in, platform: /platform/sign-in, customer: /book)
# Host ports: POSTGRES_HOST_PORT (5432), API_HOST_PORT (8080), WEB_HOST_PORT (3000)
```

Seeded logins and backend details are in [backend/README.md](backend/README.md).

## Verify

```sh
# Backend: unit + integration (real PostgreSQL; set TEST_REDIS_URL to include Redis).
# TEST_REQUIRE_DB=1 makes a missing database a failure instead of silently skipping the
# integration tests. Always set it for acceptance and CI runs.
cd backend && go vet ./... && TEST_REQUIRE_DB=1 go test ./... -count=1

# Frontend: lint, contract drift + types, unit tests, production build
cd web && npm run lint && npm run check:api && npm test && npm run build

# Acceptance (Playwright) against the running Compose stack, desktop + mobile viewports
cd web && npx playwright test                 # bundled Chromium (npx playwright install chromium)
cd web && PW_CHANNEL=chrome npx playwright test  # or an installed Chrome
```

`npm run check:api` regenerates `web/src/lib/api/openapi.generated.ts` from `api/openapi.yaml`, fails if
the committed file drifts, and type-checks `web/src/lib/api/contract-compat.ts`. That file asserts that
every response schema fits the portal types and that every request body and query parameter the portal
sends is accepted by the contract.

Measured concurrency results and how to reproduce them: [docs/testing/concurrency.md](docs/testing/concurrency.md).

In Compose, only the one-shot `migrate` job receives the schema-owner credential
(`MIGRATION_DATABASE_URL`). The API and worker connect as the non-owner runtime role, which is
subject to RLS.

Migrations can be inspected or rolled back with
`docker compose run --rm migrate migrate status` / `migrate down <steps>` / `migrate up`.

## Documentation

| Topic | Location |
|---|---|
| Architecture diagrams (nine Mermaid deliverables) | [docs/architecture/diagrams.md](docs/architecture/diagrams.md) |
| Architectural decision records | [docs/adr/](docs/adr/README.md) |
| Data dictionary | [docs/data-dictionary.md](docs/data-dictionary.md) |
| Security and scaling | [docs/security.md](docs/security.md), [docs/scaling.md](docs/scaling.md) |
| User guide | [docs/user-guide.md](docs/user-guide.md) |
| AWS deployment design and cost estimates | [docs/deployment/aws.md](docs/deployment/aws.md) |
| Terraform | [infra/terraform/](infra/terraform/) |
| CI/CD | [.github/workflows/](.github/workflows/) |
| Concurrency evidence | [docs/testing/concurrency.md](docs/testing/concurrency.md) |
