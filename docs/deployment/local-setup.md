# Local setup

The [README](../../README.md) and [backend/README.md](../../backend/README.md) are the source of truth.
This page only maps the local stack to the AWS one.

```sh
docker compose up --build        # postgres, redis, migrate, seed, api, worker, web
open http://localhost:3000       # hotel /hotel/sign-in, platform /platform/sign-in, customer /book
```

| Local (Compose) | AWS ([aws.md](aws.md)) |
|---|---|
| `postgres:17-alpine` and `backend/scripts/db-init.sh` | RDS PostgreSQL 17 and the `db-bootstrap` task, which runs the same `db-init.sql` |
| `redis:7-alpine` | ElastiCache Redis (TLS, AUTH) |
| `migrate` one-shot service (`MIGRATION_DATABASE_URL` only) | `migrate` one-off ECS task run by `deploy.yml` before services update |
| `seed` | Not deployed. In dev only, an ad hoc task (see aws.md section 6). |
| `api` on :8080, `worker`, `web` on :3000 | ECS Fargate services behind the ALB (`/api/*`, `/healthz`, `/readyz` go to api) |
| `API_INTERNAL_ORIGIN=http://api:8080` | Same value, resolved through ECS Service Connect |

To run the CI checks locally, see the README "Verify" section. The backend tests need
`TEST_DATABASE_ADMIN_URL`. Set `TEST_REQUIRE_DB=1` to make a missing database a failure, as CI does. The
Terraform checks are:

```sh
cd infra/terraform && terraform fmt -check -recursive && terraform init -backend=false && terraform validate
```
