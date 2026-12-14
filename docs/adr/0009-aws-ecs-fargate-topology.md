# ADR 0009: AWS topology on ECS Fargate, compared with a single-EC2 lower-cost alternative

## Status

Accepted. Implemented in `infra/terraform/` and `.github/workflows/deploy.yml`. Operating instructions are in
[deployment/aws.md](../deployment/aws.md).

## Context

The system has two HTTP containers (web on 3000, api on 8080), a worker with no ingress, one-shot migrate
and seed jobs, PostgreSQL 17 with `btree_gist`, and an optional Redis. Requirements are TLS, separate
database roles with secrets kept out of images, centralized logs and alarms, and keyless CI deploys. Cost
matters for a POC.

## Decision

Deploy on **ECS Fargate** behind an **ALB**, with one Terraform stack per environment (dev, staging, prod):

- **Network.** A VPC across 2 AZs, with public subnets (ALB, NAT) and private subnets (tasks, RDS,
  ElastiCache). Egress is selected by `nat_strategy`: `nat_per_az` (prod), `single_nat`, or `vpc_endpoints`
  (ECR, Logs, Secrets Manager, and S3, with no NAT).
- **ALB** with **ACM** (TLS policy `ELBSecurityPolicy-TLS13-1-2-2021-06`). HTTP 80 redirects to 443. Path
  rule `/api/*` and `/healthz` goes to the api target group, and everything else goes to web. `/readyz`
  exposes outbox counts, so it is **not publicly routed**. Only the api target-group health check calls it
  directly on the task. It returns 503 only when PostgreSQL or the migrated schema is unavailable.
- **ECS Fargate services:** `api`, `web`, and `worker`. The worker has no load balancer and its security
  group allows no ingress. Web reaches the api over **ECS Service Connect** at `http://api:8080`, which is
  the same address baked into the web image's rewrite. Services use rolling deploys
  (100 to 200 percent) with the **deployment circuit breaker and automatic rollback**. Optional CPU
  target-tracking autoscaling is enabled in prod (2 to 6 tasks, 60% CPU).
- **One-off tasks:** `migrate up`, which runs before each service update, and `db-bootstrap`, which runs
  `db-init.sql` as the RDS master to create the three roles and the database owned by `hotel_migrator`.
- **RDS PostgreSQL 17**, Multi-AZ in prod, with deletion protection, backups, and Performance Insights.
  **ElastiCache Redis** with TLS in transit and an auth token, and no snapshots, because Redis is rebuilt from
  PostgreSQL ([ADR 0004](0004-redis-cache-only.md)).
- **Secrets Manager:** one secret per role URL (`sslmode=require`), plus the Redis URL, role passwords, and
  the RDS master secret. **Each workload has its own execution role** that can read only its own secrets.
  api gets `DATABASE_URL`, `PLATFORM_DATABASE_URL`, and `REDIS_URL`. worker gets `DATABASE_URL` and
  `REDIS_URL`. migrate gets only `MIGRATION_DATABASE_URL`. web gets none. The api runs with
  `COOKIE_SECURE=true`.
- **ECR** repositories with immutable tags (git SHA). **CloudWatch Logs**, one group per workload.
  **Alarms to SNS:** ALB and target 5xx, unhealthy api or web targets, RDS CPU, connections, and free
  storage, Redis memory, and worker running count. Outbox backlog and dead alarms are wired as placeholders
  until the worker publishes `OutboxPending` and `OutboxDead`.
- **GitHub OIDC** provider and a deploy role trusted only for
  `repo:<owner>/<repo>:environment:<env>`. No static AWS keys.

## Alternatives considered

**Single EC2 instance running Docker Compose (lower cost).** One instance (for example t4g.medium) runs the
existing `docker-compose.yml`, fronted by an ALB with ACM or by Caddy with Let's Encrypt. Optionally RDS
replaces the Postgres container.

| | ECS Fargate (chosen) | Single EC2 with Compose |
|---|---|---|
| Monthly cost (rough) | Higher: ALB, NAT, at least 3 always-on tasks (5+ in prod), RDS (Multi-AZ in prod), ElastiCache | Lowest: one instance and EBS, optional ALB |
| Availability | Multi-AZ, rolling deploys with automatic rollback | Single point of failure, downtime on deploy and patching |
| Ops burden | Managed hosts, no patching | OS patching, Docker upgrades, backups if Postgres runs locally |
| Scaling | Per-service autoscaling (api, web, worker independently) | Vertical only |
| Parity with dev | Different from Compose | Identical to Compose |
| Secrets | Secrets Manager with per-workload IAM | Env files on disk or SSM fetched at boot |
| Credential separation | Enforced by IAM per task | Only by Compose file discipline |

Also considered: App Runner (no worker-without-ingress model and less network control) and EKS (excessive
for this size).

## Consequences

- Production-grade isolation: the worker is unreachable, the migrator credential exists only in the migrate
  task, and the platform credential only in the api. Each service scales independently, at a higher fixed
  cost. Using `vpc_endpoints` instead of NAT in dev and staging lowers cost.
- The single-EC2 option remains acceptable for demos and pilots with one or two hotels. The same images and
  environment variables work on both.
- Migrations must stay backward compatible with the running release (expand and contract), because old
  tasks keep serving during the rolling update.
- Open items: publish the outbox metrics from the worker, and resolve the client IP behind the ALB
  ([security](../security.md#hardening-backlog-not-yet-implemented)).
