# RDS PostgreSQL 17 in private subnets. Automated backups enable point-in-time recovery (PITR) for the
# retention window. The master password is generated and stored by RDS in Secrets Manager; it is used only
# by the one-time db-bootstrap task that creates the hotel_* roles (see backend/scripts/db-init.sql).

variable "name_prefix" { type = string }
variable "subnet_ids" { type = list(string) }
variable "security_group_id" { type = string }
variable "instance_class" { type = string }
variable "engine_version" { type = string }
variable "allocated_storage" { type = number }
variable "max_storage" { type = number }
variable "multi_az" { type = bool }
variable "backup_retention" { type = number }
variable "deletion_protection" { type = bool }
variable "performance_insight" { type = bool }

resource "aws_db_subnet_group" "this" {
  name       = "${var.name_prefix}-db"
  subnet_ids = var.subnet_ids
}

resource "aws_db_parameter_group" "this" {
  name_prefix = "${var.name_prefix}-pg17-"
  family      = "postgres17"
  description = "hotel PostgreSQL 17 parameters"

  parameter {
    name  = "rds.force_ssl"
    value = "1"
  }

  parameter {
    name  = "log_min_duration_statement"
    value = "500"
  }

  parameter {
    name  = "log_lock_waits"
    value = "1"
  }

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_db_instance" "this" {
  identifier     = "${var.name_prefix}-pg"
  engine         = "postgres"
  engine_version = var.engine_version
  instance_class = var.instance_class

  allocated_storage     = var.allocated_storage
  max_allocated_storage = var.max_storage
  storage_type          = "gp3"
  storage_encrypted     = true

  # The application database ("hotel", owned by hotel_migrator) is created by the db-bootstrap task.
  username                    = "hotel_admin"
  manage_master_user_password = true

  db_subnet_group_name   = aws_db_subnet_group.this.name
  vpc_security_group_ids = [var.security_group_id]
  parameter_group_name   = aws_db_parameter_group.this.name
  publicly_accessible    = false
  multi_az               = var.multi_az

  backup_retention_period  = var.backup_retention
  backup_window            = "03:00-04:00"
  maintenance_window       = "sun:04:30-sun:05:30"
  copy_tags_to_snapshot    = true
  delete_automated_backups = false

  auto_minor_version_upgrade  = true
  allow_major_version_upgrade = false
  apply_immediately           = false

  deletion_protection       = var.deletion_protection
  skip_final_snapshot       = !var.deletion_protection
  final_snapshot_identifier = "${var.name_prefix}-pg-final"

  performance_insights_enabled    = var.performance_insight
  enabled_cloudwatch_logs_exports = ["postgresql"]
}

output "instance_id" { value = aws_db_instance.this.identifier }
output "address" { value = aws_db_instance.this.address }
output "port" { value = aws_db_instance.this.port }
output "master_user_secret_arn" { value = aws_db_instance.this.master_user_secret[0].secret_arn }
