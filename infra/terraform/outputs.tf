# Values needed by .github/workflows/deploy.yml (set them as GitHub environment variables).

output "name_prefix" {
  description = "NAME_PREFIX: prefix of ECS services and task families."
  value       = local.name_prefix
}

output "aws_region" {
  description = "AWS_REGION."
  value       = var.aws_region
}

output "ecs_cluster_name" {
  description = "ECS_CLUSTER."
  value       = module.ecs.cluster_name
}

output "ecr_backend_repository_url" {
  description = "ECR_BACKEND_REPO."
  value       = module.ecr.repository_urls["backend"]
}

output "ecr_web_repository_url" {
  description = "ECR_WEB_REPO."
  value       = module.ecr.repository_urls["web"]
}

output "private_subnet_ids" {
  description = "PRIVATE_SUBNET_IDS (join with commas)."
  value       = module.network.private_subnet_ids
}

output "migrate_security_group_id" {
  description = "MIGRATE_SECURITY_GROUP."
  value       = module.security.migrate_sg_id
}

output "github_deploy_role_arn" {
  description = "AWS_DEPLOY_ROLE_ARN."
  value       = module.github_oidc.role_arn
}

output "github_oidc_provider_arn" {
  description = "Reuse in other environments of the same account (create_github_oidc_provider = false)."
  value       = module.github_oidc.provider_arn
}

output "alb_dns_name" {
  description = "ALB DNS name (CNAME/alias target when Route 53 is not managed here)."
  value       = module.alb.dns_name
}

output "app_url" {
  description = "APP_URL."
  value       = "https://${var.domain_name}"
}

output "rds_endpoint" {
  description = "RDS endpoint (private)."
  value       = module.database.address
}

output "rds_master_secret_arn" {
  description = "RDS-managed master user secret (used only by the db-bootstrap task)."
  value       = module.database.master_user_secret_arn
}

output "db_bootstrap_task_definition" {
  description = "One-time task that creates hotel_migrator/hotel_app/hotel_platform and the database."
  value       = module.ecs.db_bootstrap_task_family
}

output "alarm_topic_arn" {
  description = "SNS topic receiving CloudWatch alarms."
  value       = module.observability.alarm_topic_arn
}
