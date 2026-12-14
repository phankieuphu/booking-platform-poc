# Root module: composes the POC topology for one environment.
#
#   internet -> ALB (public subnets, 80->443 redirect, HTTPS)
#                 /api/*, /healthz, /readyz -> api target group (Fargate, private subnets, :8080)
#                 default -> web target group (Fargate, private subnets, :3000)
#   web -> api over ECS Service Connect (http://api:8080, matches the image build arg)
#   worker: no ingress
#   api/worker/migrate -> RDS PostgreSQL 17 (:5432), api/worker -> ElastiCache Redis (:6379)

data "aws_availability_zones" "available" {
  state = "available"
}

locals {
  name_prefix = "${var.project}-${var.environment}"
  azs         = slice(data.aws_availability_zones.available.names, 0, 2)

  github_environment = var.github_environment != "" ? var.github_environment : lookup(
    { dev = "dev", staging = "staging", prod = "production" }, var.environment, var.environment
  )
}

module "network" {
  source = "./modules/network"

  name_prefix  = local.name_prefix
  aws_region   = var.aws_region
  vpc_cidr     = var.vpc_cidr
  azs          = local.azs
  nat_strategy = var.nat_strategy
}

module "security" {
  source = "./modules/security"

  name_prefix = local.name_prefix
  vpc_id      = module.network.vpc_id
}

module "ecr" {
  source = "./modules/ecr"

  name_prefix  = local.name_prefix
  repositories = ["backend", "web"]
}

module "alb" {
  source = "./modules/alb"

  name_prefix         = local.name_prefix
  vpc_id              = module.network.vpc_id
  public_subnet_ids   = module.network.public_subnet_ids
  security_group_id   = module.security.alb_sg_id
  domain_name         = var.domain_name
  certificate_arn     = var.certificate_arn
  route53_zone_id     = var.route53_zone_id
  deletion_protection = var.alb_deletion_protection
}

module "database" {
  source = "./modules/database"

  name_prefix         = local.name_prefix
  subnet_ids          = module.network.private_subnet_ids
  security_group_id   = module.security.rds_sg_id
  instance_class      = var.db.instance_class
  engine_version      = var.db.engine_version
  allocated_storage   = var.db.allocated_storage_gb
  max_storage         = var.db.max_allocated_storage
  multi_az            = var.db.multi_az
  backup_retention    = var.db.backup_retention_days
  deletion_protection = var.db.deletion_protection
  performance_insight = var.db.performance_insights
}

module "cache" {
  source = "./modules/cache"

  name_prefix        = local.name_prefix
  subnet_ids         = module.network.private_subnet_ids
  security_group_id  = module.security.redis_sg_id
  node_type          = var.redis.node_type
  engine_version     = var.redis.engine_version
  num_cache_clusters = var.redis.num_cache_clusters
}

module "secrets" {
  source = "./modules/secrets"

  name_prefix      = local.name_prefix
  db_host          = module.database.address
  db_port          = module.database.port
  db_name          = var.db.database_name
  redis_host       = module.cache.primary_endpoint
  redis_port       = module.cache.port
  redis_auth_token = module.cache.auth_token
}

module "ecs" {
  source = "./modules/ecs"

  name_prefix        = local.name_prefix
  aws_region         = var.aws_region
  private_subnet_ids = module.network.private_subnet_ids

  security_group_ids = {
    api     = module.security.api_sg_id
    web     = module.security.web_sg_id
    worker  = module.security.worker_sg_id
    migrate = module.security.migrate_sg_id
  }

  backend_image = "${module.ecr.repository_urls["backend"]}:${var.image_tag}"
  web_image     = "${module.ecr.repository_urls["web"]}:${var.image_tag}"

  api_target_group_arn = module.alb.api_target_group_arn
  web_target_group_arn = module.alb.web_target_group_arn

  services     = var.services
  migrate_task = var.migrate_task
  autoscaling  = var.autoscaling

  # Least privilege per workload: each execution role can read only the secrets its task injects.
  secret_arns = {
    app_database_url       = module.secrets.app_database_url_arn
    platform_database_url  = module.secrets.platform_database_url_arn
    migration_database_url = module.secrets.migration_database_url_arn
    redis_url              = module.secrets.redis_url_arn
    role_passwords         = module.secrets.role_passwords_arn
    rds_master             = module.database.master_user_secret_arn
  }

  db_host          = module.database.address
  db_name          = var.db.database_name
  db_init_sql      = file("${path.module}/../../backend/scripts/db-init.sql")
  log_level        = var.app_log_level
  log_retention    = var.log_retention_days
  use_fargate_spot = var.use_fargate_spot

  enable_container_insights = var.enable_container_insights
  enable_execute_command    = var.enable_execute_command
}

module "observability" {
  source = "./modules/observability"

  name_prefix              = local.name_prefix
  alarm_email              = var.alarm_email
  alb_arn_suffix           = module.alb.alb_arn_suffix
  api_target_group_suffix  = module.alb.api_target_group_arn_suffix
  web_target_group_suffix  = module.alb.web_target_group_arn_suffix
  db_instance_id           = module.database.instance_id
  db_max_connections_alarm = var.db.max_connections_alarm
  redis_replication_group  = module.cache.replication_group_id
  ecs_cluster_name         = module.ecs.cluster_name
  outbox_metric_namespace  = module.ecs.metric_namespace
  outbox_backlog_threshold = var.outbox_backlog_threshold
}

module "github_oidc" {
  source = "./modules/github_oidc"

  name_prefix         = local.name_prefix
  github_repository   = var.github_repository
  github_environment  = local.github_environment
  create_provider     = var.create_github_oidc_provider
  existing_provider   = var.github_oidc_provider_arn
  ecr_repository_arns = values(module.ecr.repository_arns)
  ecs_cluster_arn     = module.ecs.cluster_arn
  ecs_service_arns    = values(module.ecs.service_arns)
  task_family_prefix  = local.name_prefix
  passable_role_arns  = module.ecs.passable_role_arns
}
