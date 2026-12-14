# Security groups. Ingress is granted SG-to-SG, never by CIDR, except the ALB's public listeners.
#
#   alb     80/443 from 0.0.0.0/0
#   web     3000 from alb
#   api     8080 from alb and from web (server-side rendering via Service Connect)
#   worker  no ingress
#   migrate no ingress (one-off migration and db-bootstrap tasks)
#   rds     5432 from api, worker, migrate
#   redis   6379 from api, worker

variable "name_prefix" { type = string }
variable "vpc_id" { type = string }

locals {
  groups = {
    alb     = "Public ALB"
    web     = "Web (Next.js) tasks"
    api     = "API tasks"
    worker  = "Worker tasks (no ingress)"
    migrate = "Migration / bootstrap one-off tasks (no ingress)"
    rds     = "RDS PostgreSQL"
    redis   = "ElastiCache Redis"
  }

  ingress = {
    alb_http       = { sg = "alb", port = 80, cidr = "0.0.0.0/0", src = null, desc = "HTTP from internet (redirected to HTTPS)" }
    alb_https      = { sg = "alb", port = 443, cidr = "0.0.0.0/0", src = null, desc = "HTTPS from internet" }
    web_from_alb   = { sg = "web", port = 3000, cidr = null, src = "alb", desc = "ALB to web" }
    api_from_alb   = { sg = "api", port = 8080, cidr = null, src = "alb", desc = "ALB to api" }
    api_from_web   = { sg = "api", port = 8080, cidr = null, src = "web", desc = "web to api (Service Connect)" }
    rds_from_api   = { sg = "rds", port = 5432, cidr = null, src = "api", desc = "api to PostgreSQL" }
    rds_from_wrk   = { sg = "rds", port = 5432, cidr = null, src = "worker", desc = "worker to PostgreSQL" }
    rds_from_mig   = { sg = "rds", port = 5432, cidr = null, src = "migrate", desc = "migrate to PostgreSQL" }
    redis_from_api = { sg = "redis", port = 6379, cidr = null, src = "api", desc = "api to Redis" }
    redis_from_wrk = { sg = "redis", port = 6379, cidr = null, src = "worker", desc = "worker to Redis" }
  }

  # ALB egress only to its targets; tasks egress anywhere (RDS, Redis, AWS APIs via NAT/endpoints).
  alb_egress = {
    alb_to_web = { port = 3000, dst = "web" }
    alb_to_api = { port = 8080, dst = "api" }
  }
  task_groups = ["web", "api", "worker", "migrate"]
}

resource "aws_security_group" "this" {
  for_each    = local.groups
  name        = "${var.name_prefix}-${each.key}"
  description = each.value
  vpc_id      = var.vpc_id
  tags        = { Name = "${var.name_prefix}-${each.key}" }

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_vpc_security_group_ingress_rule" "this" {
  for_each                     = local.ingress
  security_group_id            = aws_security_group.this[each.value.sg].id
  ip_protocol                  = "tcp"
  from_port                    = each.value.port
  to_port                      = each.value.port
  cidr_ipv4                    = each.value.cidr
  referenced_security_group_id = each.value.src == null ? null : aws_security_group.this[each.value.src].id
  description                  = each.value.desc
}

resource "aws_vpc_security_group_egress_rule" "alb" {
  for_each                     = local.alb_egress
  security_group_id            = aws_security_group.this["alb"].id
  ip_protocol                  = "tcp"
  from_port                    = each.value.port
  to_port                      = each.value.port
  referenced_security_group_id = aws_security_group.this[each.value.dst].id
  description                  = "ALB to ${each.value.dst}"
}

resource "aws_vpc_security_group_egress_rule" "tasks" {
  for_each          = toset(local.task_groups)
  security_group_id = aws_security_group.this[each.value].id
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
  description       = "Outbound (PostgreSQL, Redis, AWS APIs)"
}

# RDS and Redis keep no egress rules: they only answer connections.

output "alb_sg_id" { value = aws_security_group.this["alb"].id }
output "web_sg_id" { value = aws_security_group.this["web"].id }
output "api_sg_id" { value = aws_security_group.this["api"].id }
output "worker_sg_id" { value = aws_security_group.this["worker"].id }
output "migrate_sg_id" { value = aws_security_group.this["migrate"].id }
output "rds_sg_id" { value = aws_security_group.this["rds"].id }
output "redis_sg_id" { value = aws_security_group.this["redis"].id }
