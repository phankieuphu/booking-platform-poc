# terraform plan -var-file=environments/prod/prod.tfvars
environment       = "prod"
aws_region        = "us-east-1"
domain_name       = "app.hotel.example.com"
route53_zone_id   = ""
certificate_arn   = ""
github_repository = "example-org/booking-platform-poc"
# github_environment defaults to "production" for prod.

vpc_cidr     = "10.42.0.0/16"
nat_strategy = "nat_per_az"

services = {
  api    = { cpu = 1024, memory = 2048, desired_count = 2 }
  web    = { cpu = 512, memory = 1024, desired_count = 2 }
  worker = { cpu = 512, memory = 1024, desired_count = 1 }
}

autoscaling = {
  enabled        = true
  min_capacity   = 2
  max_capacity   = 6
  cpu_target_pct = 60
}

db = {
  instance_class        = "db.m7g.large"
  engine_version        = "17"
  allocated_storage_gb  = 100
  max_allocated_storage = 500
  multi_az              = true
  backup_retention_days = 35
  deletion_protection   = true
  performance_insights  = true
  max_connections_alarm = 400
  database_name         = "hotel"
}

redis = {
  node_type          = "cache.t4g.small"
  engine_version     = "7.1"
  num_cache_clusters = 2
}

alb_deletion_protection   = true
enable_container_insights = true
log_retention_days        = 90
alarm_email               = "" # e.g. "oncall@example.com"
