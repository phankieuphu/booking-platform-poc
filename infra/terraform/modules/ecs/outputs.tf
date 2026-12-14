output "cluster_name" { value = aws_ecs_cluster.this.name }
output "cluster_arn" { value = aws_ecs_cluster.this.arn }
output "service_arns" { value = { for k, s in aws_ecs_service.this : k => s.id } }
output "metric_namespace" { value = local.metric_namespace }
output "db_bootstrap_task_family" { value = aws_ecs_task_definition.this["db-bootstrap"].family }
output "log_group_names" { value = { for k, g in aws_cloudwatch_log_group.this : k => g.name } }

# Roles the CI/CD deploy role may pass when registering api/web/worker/migrate revisions. The db-bootstrap
# roles (RDS master secret) are deliberately excluded: bootstrap is an operator action.
output "passable_role_arns" {
  value = flatten([
    for w in ["api", "web", "worker", "migrate"] : [aws_iam_role.execution[w].arn, aws_iam_role.task[w].arn]
  ])
}
