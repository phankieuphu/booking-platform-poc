variable "aws_region" {
  description = "AWS region for every resource in this stack."
  type        = string
  default     = "us-east-1"
}

variable "project" {
  description = "Short project name used in resource names."
  type        = string
  default     = "hotel"
}

variable "environment" {
  description = "Environment name: dev, staging, or prod."
  type        = string

  validation {
    condition     = contains(["dev", "staging", "prod"], var.environment)
    error_message = "environment must be one of dev, staging, prod."
  }
}

# ---------------------------------------------------------------------------------------------------
# Network
# ---------------------------------------------------------------------------------------------------

variable "vpc_cidr" {
  description = "VPC CIDR. Two public and two private /20 subnets are carved from it."
  type        = string
  default     = "10.40.0.0/16"
}

variable "nat_strategy" {
  description = <<-EOT
    Outbound path for private subnets:
      single_nat    one NAT gateway shared by both AZs (cheapest with full internet egress; AZ-level SPOF for egress)
      nat_per_az    one NAT gateway per AZ (production)
      vpc_endpoints no NAT; interface/gateway endpoints for ECR, S3, CloudWatch Logs, Secrets Manager only
  EOT
  type        = string
  default     = "single_nat"

  validation {
    condition     = contains(["single_nat", "nat_per_az", "vpc_endpoints"], var.nat_strategy)
    error_message = "nat_strategy must be single_nat, nat_per_az, or vpc_endpoints."
  }
}

# ---------------------------------------------------------------------------------------------------
# Edge / TLS
# ---------------------------------------------------------------------------------------------------

variable "domain_name" {
  description = "Public host name served by the ALB, e.g. app.example.com."
  type        = string
}

variable "certificate_arn" {
  description = "Existing ACM certificate ARN for domain_name. Leave empty to request one (requires route53_zone_id)."
  type        = string
  default     = ""
}

variable "route53_zone_id" {
  description = "Hosted zone for DNS validation and the ALB alias record. Empty skips both."
  type        = string
  default     = ""
}

variable "alb_deletion_protection" {
  description = "Enable deletion protection on the ALB."
  type        = bool
  default     = false
}

# ---------------------------------------------------------------------------------------------------
# Compute (ECS Fargate)
# ---------------------------------------------------------------------------------------------------

variable "image_tag" {
  description = "Image tag for the initial task definitions. CI/CD registers new revisions afterwards."
  type        = string
  default     = "latest"
}

variable "services" {
  description = "Fargate sizing per workload. cpu in CPU units (256 = 0.25 vCPU), memory in MiB."
  type = object({
    api    = object({ cpu = number, memory = number, desired_count = number })
    web    = object({ cpu = number, memory = number, desired_count = number })
    worker = object({ cpu = number, memory = number, desired_count = number })
  })
  default = {
    api    = { cpu = 512, memory = 1024, desired_count = 1 }
    web    = { cpu = 256, memory = 512, desired_count = 1 }
    worker = { cpu = 256, memory = 512, desired_count = 1 }
  }
}

variable "migrate_task" {
  description = "Sizing of the one-off migration task."
  type        = object({ cpu = number, memory = number })
  default     = { cpu = 256, memory = 512 }
}

variable "autoscaling" {
  description = "Target-tracking autoscaling for api and web (production addition). Disabled when enabled = false."
  type = object({
    enabled        = bool
    min_capacity   = number
    max_capacity   = number
    cpu_target_pct = number
  })
  default = {
    enabled        = false
    min_capacity   = 1
    max_capacity   = 4
    cpu_target_pct = 60
  }
}

variable "use_fargate_spot" {
  description = "Run the worker on FARGATE_SPOT (cheaper; tasks can be interrupted, the outbox makes that safe)."
  type        = bool
  default     = false
}

variable "enable_container_insights" {
  description = "Enable ECS Container Insights (adds CloudWatch custom metric cost)."
  type        = bool
  default     = false
}

variable "enable_execute_command" {
  description = "Allow ECS Exec into running tasks (break-glass debugging)."
  type        = bool
  default     = false
}

variable "app_log_level" {
  description = "LOG_LEVEL for api and worker."
  type        = string
  default     = "info"
}

# ---------------------------------------------------------------------------------------------------
# Data stores
# ---------------------------------------------------------------------------------------------------

variable "db" {
  description = "RDS PostgreSQL settings."
  type = object({
    instance_class        = string
    engine_version        = string
    allocated_storage_gb  = number
    max_allocated_storage = number
    multi_az              = bool
    backup_retention_days = number
    deletion_protection   = bool
    performance_insights  = bool
    max_connections_alarm = number
    database_name         = string
  })
  default = {
    instance_class        = "db.t4g.micro"
    engine_version        = "17"
    allocated_storage_gb  = 20
    max_allocated_storage = 100
    multi_az              = false
    backup_retention_days = 7
    deletion_protection   = false
    performance_insights  = false
    max_connections_alarm = 60
    database_name         = "hotel"
  }

  validation {
    condition     = var.db.backup_retention_days >= 1
    error_message = "Automated backups (and therefore PITR) require backup_retention_days >= 1."
  }
}

variable "redis" {
  description = "ElastiCache Redis settings. num_cache_clusters > 1 enables Multi-AZ automatic failover."
  type = object({
    node_type          = string
    engine_version     = string
    num_cache_clusters = number
  })
  default = {
    node_type          = "cache.t4g.micro"
    engine_version     = "7.1"
    num_cache_clusters = 1
  }
}

# ---------------------------------------------------------------------------------------------------
# Observability
# ---------------------------------------------------------------------------------------------------

variable "log_retention_days" {
  description = "CloudWatch Logs retention for all ECS log groups."
  type        = number
  default     = 14
}

variable "alarm_email" {
  description = "Optional e-mail subscribed to the alarm SNS topic."
  type        = string
  default     = ""
}

variable "outbox_backlog_threshold" {
  description = "Alarm when the OutboxPending custom metric stays above this value."
  type        = number
  default     = 100
}

# ---------------------------------------------------------------------------------------------------
# CI/CD
# ---------------------------------------------------------------------------------------------------

variable "github_repository" {
  description = "GitHub repository allowed to assume the deploy role, as owner/name."
  type        = string
}

variable "github_environment" {
  description = "GitHub Actions environment whose OIDC token may assume the deploy role. Defaults per environment (dev, staging, production)."
  type        = string
  default     = ""
}

variable "create_github_oidc_provider" {
  description = "Create the account-wide GitHub OIDC provider. Set false in additional environments of the same account."
  type        = bool
  default     = true
}

variable "github_oidc_provider_arn" {
  description = "Existing GitHub OIDC provider ARN, used when create_github_oidc_provider = false."
  type        = string
  default     = ""
}
