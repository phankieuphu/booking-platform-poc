# terraform plan -var-file=environments/dev/dev.tfvars
environment       = "dev"
aws_region        = "us-east-1"
domain_name       = "dev.hotel.example.com"
route53_zone_id   = "" # set to request + validate the ACM certificate and create the alias record
certificate_arn   = "" # or supply an existing certificate
github_repository = "example-org/booking-platform-poc"

vpc_cidr     = "10.40.0.0/16"
nat_strategy = "single_nat"

services = {
  api    = { cpu = 256, memory = 512, desired_count = 1 }
  web    = { cpu = 256, memory = 512, desired_count = 1 }
  worker = { cpu = 256, memory = 512, desired_count = 1 }
}
use_fargate_spot = true

db = {
  instance_class        = "db.t4g.micro"
  engine_version        = "17"
  allocated_storage_gb  = 20
  max_allocated_storage = 50
  multi_az              = false
  backup_retention_days = 1
  deletion_protection   = false
  performance_insights  = false
  max_connections_alarm = 60
  database_name         = "hotel"
}

redis = {
  node_type          = "cache.t4g.micro"
  engine_version     = "7.1"
  num_cache_clusters = 1
}

log_retention_days     = 7
enable_execute_command = true
