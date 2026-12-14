# AWS deployment design

This document describes how the booking platform runs on AWS. It implements
[ADR 0009](../adr/0009-aws-ecs-fargate-topology.md) with the Terraform in [`infra/terraform`](../../infra/terraform)
and the workflows in [`.github/workflows`](../../.github/workflows). To run locally, see
[local-setup.md](local-setup.md) and the [README](../../README.md).

The ECS deployment uses the same images and environment variables as `docker-compose.yml`. Only the place
each value comes from changes: it is a Secrets Manager secret instead of a literal.

## 1. Services

### Required for the POC

| Concern | AWS service | Terraform module |
|---|---|---|
| Network | VPC with 2 public and 2 private subnets in 2 AZs, IGW, NAT gateway or VPC endpoints | `modules/network` |
| TLS and routing | ALB, ACM certificate, optional Route 53 alias | `modules/alb` |
| Compute | ECS Fargate cluster with services `api`, `web`, `worker`, one-off tasks `migrate` and `db-bootstrap`, and Service Connect | `modules/ecs` |
| Database | RDS PostgreSQL 17 with gp3 storage, encryption, automated backups and PITR, `rds.force_ssl=1` | `modules/database` |
| Cache | ElastiCache Redis 7 with TLS in transit, AUTH token, and encryption at rest | `modules/cache` |
| Images | ECR (`<prefix>-backend`, `<prefix>-web`), immutable tags, scan on push, keeps the last 30 images | `modules/ecr` |
| Secrets | Secrets Manager (one secret per connection string) and the RDS-managed master secret | `modules/secrets` |
| Logs and alarms | CloudWatch Logs (one group per workload, with a retention period), CloudWatch alarms, SNS | `modules/ecs`, `modules/observability` |
| CI/CD identity | GitHub OIDC provider and a deploy role scoped to one environment | `modules/github_oidc` |

### Optional production additions

| Addition | Why | How |
|---|---|---|
| RDS Multi-AZ | Synchronous standby. Failover takes about 60 to 120 s instead of hours of restore. | `db.multi_az = true` (prod.tfvars) |
| Longer backup retention | 35-day PITR window | `db.backup_retention_days = 35` |
| api/web autoscaling, at least 2 tasks | Survives losing a task or an AZ, absorbs peaks | `autoscaling.enabled = true`, `desired_count = 2` |
| NAT per AZ | Outbound traffic keeps working if one AZ fails | `nat_strategy = "nat_per_az"` |
| Redis replica and failover | Fewer cold-cache periods. Not needed for correctness ([ADR 0004](../adr/0004-redis-cache-only.md)). | `redis.num_cache_clusters = 2` |
| AWS WAF on the ALB | Managed rule groups, rate limits on `/api/v1/auth/*` and public lookup | Not in Terraform yet: add `aws_wafv2_web_acl` and an association |
| CloudFront | Edge caching of `/_next/static/*`, TLS at the edge, shields the ALB | Not in Terraform yet |
| SES | Transactional email (confirmations) when the outbox notification handler sends real mail | Not in Terraform yet |
| Container Insights, Performance Insights | Per-task and per-query visibility | `enable_container_insights`, `db.performance_insights` |
| Separate AWS accounts per environment | Limits the damage from a mistake or compromise | AWS Organizations. The OIDC provider is created per account. |

### Lower-cost alternative: one EC2 instance with Docker Compose

For demos and pilots with one or two hotels:

- One EC2 instance (`t3.small` or `t3.medium`, x86 to match the CI-built `amd64` images; Graviton `t4g`
  needs multi-arch builds) runs the existing images with Compose. A Compose override removes the
  `postgres` service and points the three database URLs at RDS. Redis runs as a container.
- **Caddy** terminates TLS with automatic Let's Encrypt certificates. It proxies `/api/*` and `/healthz` to
  `127.0.0.1:8080` (`/readyz` stays host-local) and everything else to `127.0.0.1:3000`. The security group allows 80/443
  from the internet and SSH or SSM only from operators. Prefer SSM Session Manager and leave port 22 closed.
- **Managed RDS PostgreSQL** (db.t4g.micro) still provides PITR. This is the main reason not to run Postgres
  in a container.
- Secrets live in SSM Parameter Store (standard tier, free) and are fetched at boot into an env file
  readable only by root.

Trade-offs compared with Fargate:

| | Single EC2 + Compose | ECS Fargate |
|---|---|---|
| Deploy downtime | `docker compose up -d` recreates containers. Expect about 10 to 60 s of 502s unless you run blue/green on the host. | Rolling, zero-downtime, gated by health checks |
| Patching | You own OS, Docker, and Caddy updates and reboots | AWS patches the hosts |
| Failure and restore | Instance or AZ loss means a full outage until you rebuild the host from an AMI or user data, re-fetch secrets, and repoint DNS. That takes 30 to 60 minutes and is a manual runbook that must be practised. | The scheduler replaces tasks automatically |
| Scaling | Vertical only, with downtime | Per service, horizontal |
| Secret isolation | All containers share one host and one env file, so the migrator credential is on the box | Per-task execution roles, so the migrator secret reaches only the migrate task |
| Cost | About $37 to $71 a month (section 9) | About $134 to $178 a month baseline |

Moving from EC2 to Fargate later needs no code changes, because the images and environment variables are
the same.

## 2. Environments

| | dev | staging | prod |
|---|---|---|---|
| Purpose | Integration and demos. Seed data allowed. | Release candidate, production-like data shape, no real PII | Customers |
| tfvars | `environments/dev/dev.tfvars` | `environments/staging/staging.tfvars` | `environments/prod/prod.tfvars` |
| GitHub environment | `dev` | `staging` | `production` (required reviewers, `main` only) |
| VPC CIDR | 10.40.0.0/16 | 10.41.0.0/16 | 10.42.0.0/16 (non-overlapping, so peering stays possible) |
| Egress | single NAT | single NAT | NAT per AZ |
| Tasks (api/web/worker) | 1/1/1, worker on Spot | 1/1/1 | 2/2/1, autoscaling 2 to 6 |
| RDS | t4g.micro, 1-day backups | t4g.small, 7 days, deletion protection | m7g.large Multi-AZ, 35 days, deletion protection |
| Log retention | 7 days | 14 days | 90 days |

Each environment has its own state file (`environments/<env>/backend.hcl`, S3 with a DynamoDB lock; see
`backend.tf`). The preferred setup is one AWS account per environment. If dev and staging share an
account, set `create_github_oidc_provider = false` in the second one and pass `github_oidc_provider_arn`.

The baseline runs 1 api task and 1 web task to keep the POC cheap. ADR 0009 asks for at least 2 of each.
prod.tfvars meets that, and staging should too once it carries real traffic.

## 3. Network layout

```
VPC 10.4x.0.0/16 (2 AZs)
├── public  10.4x.0.0/20  (AZ a)   ALB node, NAT GW
├── public  10.4x.16.0/20 (AZ b)   ALB node, (NAT GW in nat_per_az)
├── private 10.4x.128.0/20 (AZ a)  ECS tasks, RDS primary, Redis primary
└── private 10.4x.144.0/20 (AZ b)  ECS tasks, RDS standby (Multi-AZ), Redis replica
```

- No task has a public IP. RDS and Redis are not publicly accessible.
- Private route tables send `0.0.0.0/0` to the NAT gateway: the shared one (`single_nat`) or the one in
  the same AZ (`nat_per_az`).
- `nat_strategy = "vpc_endpoints"` removes NAT and adds interface endpoints for `ecr.api`, `ecr.dkr`,
  `logs`, and `secretsmanager`. An S3 gateway endpoint for ECR layers is always created and is free. Tasks
  then have **no internet egress**. That suits the POC because the payment provider is simulated, but the
  `db-bootstrap` task pulls `postgres:17-alpine` from public ECR, so mirror that image into ECR first. At
  this scale four interface endpoints in two AZs cost **more** than one NAT gateway (section 9). Choose
  endpoints for the egress lockdown, not to save money.

## 4. Security groups

| SG | Inbound | Outbound |
|---|---|---|
| alb | 80, 443 from `0.0.0.0/0` | 3000 to web SG, 8080 to api SG |
| web | 3000 from alb SG | any (NAT, Service Connect to api) |
| api | 8080 from alb SG and from web SG | any |
| worker | **none** | any |
| migrate (migrate and db-bootstrap tasks) | **none** | any |
| rds | 5432 from api, worker, and migrate SGs | none |
| redis | 6379 from api and worker SGs | none |

Ingress always references a security group, never a CIDR, except for the ALB's public listeners. Web has no
access to RDS or Redis.

## 5. Request routing and service communication

```
browser ──HTTPS──► ALB :443 ──/api/*, /healthz──► api target group (ip, :8080, health /readyz)
                   │         └──default──────────────────► web target group (ip, :3000, health /)
                   └ :80 → 301 to https

web (SSR / Next.js /api/v1 rewrite) ──Service Connect──► http://api:8080
api, worker ──TLS──► RDS :5432 (sslmode=require)
api, worker ──TLS──► Redis :6379 (rediss:// with AUTH)
```

- Browser calls to `/api/v1/*` hit the api target group directly through the ALB. They never pass through
  Next.js.
- Server-side requests from Next.js, and its `/api/v1` rewrite fallback, use `http://api:8080`. Next.js
  resolves rewrites **at build time**, so CI builds the web image with `API_INTERNAL_ORIGIN=http://api:8080`,
  the same value Compose uses. ECS Service Connect publishes the api service under the client alias
  `api:8080` in the `<prefix>.internal` namespace. Each api and web task runs a Service Connect proxy
  sidecar, which takes some of the task's CPU and memory.
- The worker has no listener. It polls the outbox in PostgreSQL ([ADR 0005](../adr/0005-transactional-outbox.md)).
- ALB settings: TLS policy `ELBSecurityPolicy-TLS13-1-2-2021-06`, `drop_invalid_header_fields`, and a 30 s
  deregistration delay, which fits within the api's 15 s graceful shutdown plus in-flight requests.
- The api runs with `COOKIE_SECURE=true`.

## 6. Database access and roles

The three roles come from [`backend/scripts/db-init.sql`](../../backend/scripts/db-init.sql), the same file
Compose and CI use:

| Role | Privileges | Secret | Injected into |
|---|---|---|---|
| `hotel_migrator` | Owns the `hotel` database and schema, runs DDL. Never used by running services. | `<prefix>/migration-database-url` | **migrate task only** (`MIGRATION_DATABASE_URL`) |
| `hotel_app` | Runtime role: not an owner, `NOBYPASSRLS`, so tenant RLS applies | `<prefix>/app-database-url` | api, worker (`DATABASE_URL`) |
| `hotel_platform` | Platform administration, `NOBYPASSRLS`, reads only through explicit RLS policies, audited | `<prefix>/platform-database-url` | api only (`PLATFORM_DATABASE_URL`) |
| RDS master `hotel_admin` | `rds_superuser`. Used once to bootstrap and for break-glass. | RDS-managed secret | `db-bootstrap` task only |

This mirrors `docker-compose.yml`: only `migrate` gets `MIGRATION_DATABASE_URL`. The api and seed get
`DATABASE_URL` and `PLATFORM_DATABASE_URL`. The worker gets only `DATABASE_URL`.

IAM enforces this as well as the task definitions. **Each workload has its own execution role**, and that
role may call `secretsmanager:GetSecretValue` only on its own secrets. A task definition that references the
migrator secret from the api's execution role would fail to start. The CI deploy role may pass the
api/web/worker/migrate roles, but **not** the db-bootstrap roles.

**One-time bootstrap per environment**, after `terraform apply`:

```sh
aws ecs run-task --cluster <prefix>-cluster --launch-type FARGATE \
  --task-definition <prefix>-db-bootstrap \
  --network-configuration "awsvpcConfiguration={subnets=[<private-a>,<private-b>],securityGroups=[<migrate-sg>]}"
```

The task runs `db-init.sql` with the generated passwords (`<prefix>/db-role-passwords`). It then grants
`hotel_migrator` to the master user, which RDS requires before the master can create a database owned by
another role. Finally it creates the `hotel` database owned by `hotel_migrator` and installs `btree_gist`.
It can be re-run safely, and re-running it also rotates the role passwords to the values in Secrets Manager.

Connection budget: pool size × task count across api and worker must stay below the instance's
`max_connections`. That limit is roughly 80 to 110 on db.t4g.micro and several hundred on m7g.large. The
`rds-connections` alarm threshold is set per environment.

Demo data (dev only): run `seed` as an ad hoc task from the api task definition, which already has
`DATABASE_URL` and `PLATFORM_DATABASE_URL`:
`aws ecs run-task ... --task-definition <prefix>-api --overrides '{"containerOverrides":[{"name":"api","command":["seed"]}]}'`.
Never seed staging or prod.

## 7. Secrets

- Terraform generates the role passwords (alphanumeric, 32 characters) and the Redis AUTH token, and stores
  the full URLs in Secrets Manager. **These values are in Terraform state**, so the state bucket must be
  private, versioned, and SSE-KMS encrypted, with access limited to the infrastructure pipeline.
- RDS creates and stores the master password (`manage_master_user_password`). Terraform never sees it.
- ECS injects secrets as environment variables when a task starts. Images and task definitions contain
  only ARNs.
- Rotation: replace the `random_password`, apply, re-run `db-bootstrap`, then redeploy api, worker, and
  migrate so new tasks read the new values. Old tasks keep their old connections until they are replaced,
  so rotate during a deploy window.
- Hardening backlog: use a customer-managed KMS key for secrets, `sslmode=verify-full` with the RDS CA
  bundle in the image, and IAM database authentication. See also [security.md](../security.md).

## 8. Operations

### Backups and recovery

| Store | Backup | Recovery |
|---|---|---|
| RDS PostgreSQL | Automated daily snapshots and transaction logs give **point-in-time recovery** to any second within the retention period (1, 7, or 35 days). A final snapshot is taken on delete when deletion protection is on. | Restore to a **new** instance (`aws rds restore-db-instance-to-point-in-time`), check it, then point the three URL secrets at the new endpoint (or swap identifiers) and redeploy. Expect 20 to 60 minutes depending on size. |
| Redis | None (`snapshot_retention_limit = 0`) | Not needed. Redis only caches availability, mirrors holds, and backs rate limits. PostgreSQL is authoritative, and the app bypasses Redis through a circuit breaker. A new empty cluster refills itself. |
| Images | ECR keeps the last 30 images per repository | Redeploy any SHA still in ECR |
| Infrastructure | Terraform state (versioned S3) | `terraform apply` |

**Restore drills:** once a quarter in staging, and before go-live in prod, restore PITR to a new instance,
run `migrate status` against it, run the smoke checks, and record the time taken (RTO) and the data-loss
window (RPO, normally under 5 minutes). Copy production snapshots to another account or Region with AWS
Backup once the system holds real customer data.

### CI/CD and migration order

`ci.yml` runs on every PR and on pushes to `main`:

- **backend:** gofmt, `go vet`, and `go test -race` against `postgres:17` and `redis:7` service containers.
  Roles are created with `db-init.sql`, and `TEST_REQUIRE_DB=1` makes integration tests fail rather than
  skip when the database is missing.
- **web:** lint, typecheck, unit tests, `check:api` (contract drift), and build.
- **openapi:** Redocly lint.
- **terraform:** fmt and validate.
- **e2e:** Compose stack plus Playwright, with the report uploaded as an artifact.
- **images:** on `main` only, after everything above passes, images tagged with the commit SHA are pushed
  to GHCR.

`deploy.yml` is started manually (`workflow_dispatch`) for `staging` or `production`. The job runs in that
GitHub environment, so production's required reviewers approve before any AWS credentials are issued. Its
steps:

1. Assume the environment's deploy role through OIDC. The trust policy allows only
   `repo:<owner>/<repo>:environment:<env>`.
2. Build the backend and web images and push them to ECR, tagged with the commit SHA. A step is skipped if
   the tag already exists, because tags are immutable.
3. Register new revisions of the `migrate`, `api`, `worker`, and `web` task definitions. Only the image
   changes. Terraform keeps ownership of secrets, roles, and sizing, and ignores later `task_definition`
   drift on the services.
4. **Run the migrate task and wait for it.** A non-zero exit stops the deploy before any service changes.
5. Update **api**, then **worker**, then **web**, waiting for each to become stable.
6. Check that each service runs the new revision, so a circuit-breaker rollback fails the job, then
   smoke-check `/` and `/healthz` through the ALB (`/readyz` is not publicly routed; check target health instead).

During the rolling update, old and new tasks run side by side against the **new** schema, so migrations
must follow expand/contract:

- Add nullable columns and new tables first. Backfill afterwards.
- Drop or rename only in a later release, once no running version uses the old shape.

Avoid `migrate down` in staging and prod. Fix forward with a new migration.

### Rollout health checks

| Check | Where | Meaning |
|---|---|---|
| `/healthz` | api container health check (`wget` in the image) | Liveness: the process is up |
| `/readyz` | api target group health check (200 healthy, 503 unhealthy) | PostgreSQL is reachable and the schema is migrated (`app_outbox_backlog()` exists). Redis is reported as `ok`, `degraded`, or `disabled` and does not fail readiness. |
| `/` | web target group and web container health check | Next.js server responds |
| Deployment circuit breaker | All services | Automatic rollback when new tasks keep failing to start or to pass health checks |

New ALB targets get a 60 s grace period. Deployments keep 100% minimum healthy and allow up to 200%
maximum, so capacity never drops during a rollout.

### Rollback

- **Automatic:** the ECS circuit breaker returns to the last stable revision. The deploy job then fails at
  its revision check.
- **Manual (application):** re-run `deploy.yml` from the last good commit. Images are tagged by SHA, and the
  migrate step does nothing because the schema is already newer. To skip CI, run
  `aws ecs update-service --service <prefix>-<svc> --task-definition <prefix>-<svc>:<previous revision>`.
- **Schema:** expand/contract keeps older application versions working on the newer schema. A destructive
  migration needs a fix-forward or a PITR restore. Plan these explicitly.
- **Data corruption:** PITR to a new instance just before the incident (section 8, Backups and recovery).

### Observability

- **Logs:** JSON `slog` output goes to CloudWatch Logs at `/ecs/<prefix>/{api,web,worker,migrate,db-bootstrap}`
  with per-environment retention. Use Logs Insights for queries, for example
  `fields @timestamp, level, msg, err | filter level = "ERROR"`. RDS PostgreSQL logs are exported as well,
  including statements slower than 500 ms and lock waits.
- **Alarms** (sent to the `<prefix>-alarms` SNS topic, with optional email):
  - ALB 5xx, api target 5xx, and unhealthy api and web targets
  - RDS CPU above 80%, connection count, and free storage below 2 GiB
  - Redis memory above 80%
  - worker running count below 1 (requires Container Insights)
  - **outbox backlog** (`OutboxPending`) and **dead letters** (`OutboxDead`)
- **Outbox metrics are placeholders.** Nothing publishes `OutboxPending` or `OutboxDead` yet, so those alarms
  stay at `notBreaching`. The worker's task role already allows `cloudwatch:PutMetricData` in namespace
  `Hotel/<prefix>`. Have the worker publish `app_outbox_backlog()` (which `/readyz` already reports) every
  minute with dimension `Environment=<prefix>`.
- **Backlog:** OpenTelemetry traces (ADOT sidecar to X-Ray), ALB access logs to S3, and a CloudWatch
  dashboard.

### First-time provisioning

1. Create the state bucket and lock table, uncomment `backend.tf`, then run
   `terraform init -backend-config=environments/<env>/backend.hcl`.
2. Run `terraform apply -var-file=environments/<env>/<env>.tfvars -target=module.ecr` and push a first
   image pair. Alternatively, apply everything at once and accept that services fail until the first deploy.
3. Run `terraform apply -var-file=... -var image_tag=<sha>`.
4. Run the `db-bootstrap` task (section 6).
5. Copy the `terraform output` values into the GitHub environment variables listed at the top of
   `deploy.yml`, then run the Deploy workflow. It migrates and rolls out the services.

`desired_count` is ignored after the service is created, so autoscaling or the CLI can own it. Change task
counts with `aws ecs update-service --desired-count` or through the autoscaling limits.

## 9. Cost estimates

> **Assumptions.** These are approximate **us-east-1 on-demand list prices**, Linux/x86, 730 hours a month,
> USD, excluding tax, Savings Plans, Reserved Instances, and the Free Tier (except the 100 GB a month of
> free internet data transfer out). Prices change. **Re-check them with the AWS Pricing Calculator at
> delivery time.** Figures are rounded.

### Unit prices used

| Item | Price |
|---|---|
| Fargate vCPU / GB memory | $0.04048 per vCPU-hour, $0.004445 per GB-hour (Spot about 70% less) |
| RDS PostgreSQL db.t4g.micro / small / m7g.large (Single-AZ) | $0.016 / $0.032 / about $0.168 per hour (Multi-AZ doubles this) |
| RDS gp3 storage | $0.115 per GB-month ($0.23 Multi-AZ). Backup storage up to the DB size is free, then $0.095 per GB-month. |
| ElastiCache cache.t4g.micro / small | $0.016 / $0.032 per node-hour |
| ALB | $0.0225 per hour plus $0.008 per LCU-hour |
| NAT gateway | $0.045 per hour plus $0.045 per GB processed |
| Public IPv4 address (ALB nodes, NAT EIP) | $0.005 per hour each |
| Interface VPC endpoint | $0.01 per hour per AZ plus $0.01 per GB |
| Data transfer out to internet | First 100 GB a month free, then $0.09 per GB |
| CloudWatch Logs | $0.50 per GB ingested, $0.03 per GB-month stored |
| CloudWatch alarms / custom metrics | $0.10 per alarm-month / $0.30 per metric-month |
| Secrets Manager | $0.40 per secret-month (6 secrets including the RDS master) |
| ECR storage | $0.10 per GB-month |
| Route 53 hosted zone | $0.50 per month (ACM public certificates are free) |

### Baseline POC (staging sizing, single NAT)

Sizing: api 0.5 vCPU / 1 GB, web 0.25 / 0.5, worker 0.25 / 0.5, which totals 1 vCPU and 2 GB. RDS is a
Single-AZ db.t4g.micro with 20 GB. Redis is one cache.t4g.micro node.

**Fixed (hourly) costs:**

| Line item | Calculation | $/month |
|---|---|---|
| Fargate vCPU | 1 vCPU × 730 h × $0.04048 | 29.55 |
| Fargate memory | 2 GB × 730 h × $0.004445 | 6.49 |
| RDS instance | db.t4g.micro × 730 h | 11.68 |
| RDS storage | 20 GB gp3 | 2.30 |
| ElastiCache | 1 × cache.t4g.micro | 11.68 |
| ALB (hourly) | 730 h × $0.0225 | 16.43 |
| NAT gateway (hourly) | 1 × 730 h × $0.045 | 32.85 |
| Public IPv4 | 2 ALB + 1 NAT EIP | 10.95 |
| Secrets Manager | 6 secrets | 2.40 |
| CloudWatch alarms | 11 alarms | 1.10 |
| ECR, Route 53 | about 3 GB of images, 1 zone | 1.50 |
| **Fixed subtotal** | | **≈ 127** |

**Usage costs by scenario:**

| Line item | Low (demo: 1 to 3 hotels, under 1 M requests a month) | Moderate (pilot: 10 to 30 hotels, about 10 M requests a month) |
|---|---|---|
| ALB LCUs | about 1 LCU average: 5.84 | about 3 LCU: 17.52 |
| NAT data processed | 5 GB: 0.23 | 50 GB: 2.25 |
| Data transfer out | 10 GB (free tier): 0.00 | 200 GB: 100 GB × $0.09 = 9.00 |
| CloudWatch Logs | 2 GB ingested and stored: 1.06 | 20 GB: 10.60 |
| Migrate tasks | about 20 runs × 2 min: under 0.10 | under 0.10 |
| **Usage subtotal** | **≈ 7** | **≈ 39** |
| **Monthly total** | **≈ $134** | **≈ $166** (≈ $178 if RDS moves to t4g.small) |

Notes:

- The NAT gateway (≈ $33) and the ALB (≈ $16 plus IPv4) are about 45% of the baseline. They do not shrink
  with traffic.
- dev sizing (every service at 0.25 vCPU / 0.5 GB, worker on Spot, 1-day backups) is about $115 a month.
- `nat_strategy = "vpc_endpoints"` replaces the ≈ $33 NAT gateway and its EIP with 4 endpoints × 2 AZs ×
  $7.30, which is ≈ $58 a month. It **costs more** at this scale and is chosen for removing egress, not for
  savings.

### Production additions (prod.tfvars), on top of the moderate baseline

| Addition | Calculation | +$/month |
|---|---|---|
| Larger and more Fargate tasks | 3.5 vCPU / 7 GB total (api 2 × 1/2, web 2 × 0.5/1, worker 0.5/1) = 126.14, minus baseline 36.04 | +90 |
| Autoscaling headroom | For example 2 extra api tasks for about 100 h a month at peak | +10 |
| RDS db.m7g.large Multi-AZ | 2 × $0.168 × 730 = 245.28, minus 11.68 | +234 |
| RDS storage | 100 GB Multi-AZ gp3 = 23.00, minus 2.30 | +21 |
| Backup retention 35 days | About 100 GB of backups beyond the free allowance | +10 |
| Redis 2 × cache.t4g.small (failover) | 46.72, minus 11.68 | +35 |
| Second NAT gateway and EIP | 32.85 + 3.65 | +37 |
| AWS WAF | $5 web ACL, about 5 rules or managed groups at $1, $0.60 per M requests × 10 M | +16 |
| Container Insights, Performance Insights (7-day free tier) | Rough estimate | +15 |
| Logs at 90-day retention | About 60 GB stored × $0.03 | +2 |
| CloudFront (optional) | Within the always-free 1 TB and 10 M requests at moderate usage. About $0.085 per GB beyond that. | +0 to 20 |
| SES (optional) | $0.10 per 1,000 emails, for example 10 k a month | +1 |
| **Production total (moderate usage)** | ≈ 166 + 471 | **≈ $640 a month** |

A 1-year Compute Savings Plan (Fargate) and RDS Reserved Instances typically take 20% to 40% off the
largest lines.

### Lower-cost alternative (single EC2 + Compose + Caddy + RDS)

| Line item | Low | Moderate |
|---|---|---|
| EC2 instance | t3.small: 15.18 | t3.medium: 30.37 |
| EBS gp3 30 GB and weekly snapshots | 3.40 | 3.40 |
| Public IPv4 (Elastic IP) | 3.65 | 3.65 |
| RDS db.t4g.micro and 20 GB | 13.98 | 13.98 |
| Redis | in a container: 0 | 0 |
| ALB / NAT | none (Caddy on the instance, public subnet): 0 | 0 |
| CloudWatch Logs (agent) | 1.06 | 10.60 |
| Data transfer out | 0.00 | 9.00 |
| **Monthly total** | **≈ $37** | **≈ $71** |

The cost of the trade-offs in section 1 (deploy downtime, patching, manual host restore) is operator time,
which these figures leave out.
