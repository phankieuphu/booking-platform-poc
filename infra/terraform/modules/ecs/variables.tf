variable "name_prefix" { type = string }
variable "aws_region" { type = string }
variable "private_subnet_ids" { type = list(string) }

variable "security_group_ids" {
  type = object({ api = string, web = string, worker = string, migrate = string })
}

variable "backend_image" { type = string }
variable "web_image" { type = string }
variable "api_target_group_arn" { type = string }
variable "web_target_group_arn" { type = string }

variable "services" {
  type = object({
    api    = object({ cpu = number, memory = number, desired_count = number })
    web    = object({ cpu = number, memory = number, desired_count = number })
    worker = object({ cpu = number, memory = number, desired_count = number })
  })
}

variable "migrate_task" {
  type = object({ cpu = number, memory = number })
}

variable "autoscaling" {
  type = object({ enabled = bool, min_capacity = number, max_capacity = number, cpu_target_pct = number })
}

variable "secret_arns" {
  type = object({
    app_database_url       = string
    platform_database_url  = string
    migration_database_url = string
    redis_url              = string
    role_passwords         = string
    rds_master             = string
  })
}

variable "db_host" { type = string }
variable "db_name" { type = string }

variable "db_init_sql" {
  description = "Contents of backend/scripts/db-init.sql, executed by the db-bootstrap task."
  type        = string
}

variable "log_level" { type = string }
variable "log_retention" { type = number }
variable "use_fargate_spot" { type = bool }
variable "enable_container_insights" { type = bool }
variable "enable_execute_command" { type = bool }
