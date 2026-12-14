# terraform plan -var-file=environments/staging/staging.tfvars
environment       = "staging"
aws_region        = "us-east-1"
domain_name       = "staging.hotel.example.com"
route53_zone_id   = ""
certificate_arn   = ""
github_repository = "example-org/booking-platform-poc"

# Same account as dev? Reuse its OIDC provider:
# create_github_oidc_provider = false
# github_oidc_provider_arn    = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"

vpc_cidr     = "10.41.0.0/16"
nat_strategy = "single_nat"

services = {
  api    = { cpu = 512, memory = 1024, desired_count = 1 }
  web    = { cpu = 256, memory = 512, desired_count = 1 }
  worker = { cpu = 256, memory = 512, desired_count = 1 }
}

db = {
  instance_class        = "db.t4g.small"
  engine_version        = "17"
  allocated_storage_gb  = 20
  max_allocated_storage = 100
  multi_az              = false
  backup_retention_days = 7
  deletion_protection   = true
  performance_insights  = false
  max_connections_alarm = 120
  database_name         = "hotel"
}

redis = {
  node_type          = "cache.t4g.micro"
  engine_version     = "7.1"
  num_cache_clusters = 1
}

log_retention_days = 14
alarm_email        = "" # e.g. "oncall@example.com"
