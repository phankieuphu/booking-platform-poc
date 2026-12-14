# ElastiCache Redis (cache, hold mirror, rate limits). PostgreSQL is the source of truth; Redis can be
# lost and rebuilt, and the app bypasses it through a circuit breaker when unavailable.

variable "name_prefix" { type = string }
variable "subnet_ids" { type = list(string) }
variable "security_group_id" { type = string }
variable "node_type" { type = string }
variable "engine_version" { type = string }
variable "num_cache_clusters" { type = number }

resource "random_password" "auth" {
  length  = 40
  special = false
}

resource "aws_elasticache_subnet_group" "this" {
  name       = "${var.name_prefix}-redis"
  subnet_ids = var.subnet_ids
}

resource "aws_elasticache_replication_group" "this" {
  replication_group_id = "${var.name_prefix}-redis"
  description          = "${var.name_prefix} cache"
  engine               = "redis"
  engine_version       = var.engine_version
  node_type            = var.node_type
  port                 = 6379
  parameter_group_name = "default.redis7"

  num_cache_clusters         = var.num_cache_clusters
  automatic_failover_enabled = var.num_cache_clusters > 1
  multi_az_enabled           = var.num_cache_clusters > 1

  subnet_group_name  = aws_elasticache_subnet_group.this.name
  security_group_ids = [var.security_group_id]

  at_rest_encryption_enabled = true
  transit_encryption_enabled = true
  auth_token                 = random_password.auth.result

  snapshot_retention_limit = 0 # nothing to restore: Redis is rebuilt from PostgreSQL
  maintenance_window       = "sun:05:30-sun:06:30"
  apply_immediately        = false
}

output "replication_group_id" { value = aws_elasticache_replication_group.this.id }
output "primary_endpoint" { value = aws_elasticache_replication_group.this.primary_endpoint_address }
output "port" { value = aws_elasticache_replication_group.this.port }

output "auth_token" {
  value     = random_password.auth.result
  sensitive = true
}
