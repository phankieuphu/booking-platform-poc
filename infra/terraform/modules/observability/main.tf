# Alarms -> SNS. Log groups live with the ECS module (one per workload, fixed retention).

variable "name_prefix" { type = string }
variable "alarm_email" { type = string }
variable "alb_arn_suffix" { type = string }
variable "api_target_group_suffix" { type = string }
variable "web_target_group_suffix" { type = string }
variable "db_instance_id" { type = string }
variable "db_max_connections_alarm" { type = number }
variable "redis_replication_group" { type = string }
variable "ecs_cluster_name" { type = string }
variable "outbox_metric_namespace" { type = string }
variable "outbox_backlog_threshold" { type = number }

resource "aws_sns_topic" "alarms" {
  name = "${var.name_prefix}-alarms"
}

resource "aws_sns_topic_subscription" "email" {
  count     = var.alarm_email != "" ? 1 : 0
  topic_arn = aws_sns_topic.alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

locals {
  actions = [aws_sns_topic.alarms.arn]

  alarms = {
    alb-5xx = {
      description = "ALB-generated 5xx (no healthy target, timeouts)"
      namespace   = "AWS/ApplicationELB"
      metric      = "HTTPCode_ELB_5XX_Count"
      statistic   = "Sum"
      threshold   = 10
      periods     = 1
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ LoadBalancer = var.alb_arn_suffix })
    }
    api-5xx = {
      description = "API target 5xx responses"
      namespace   = "AWS/ApplicationELB"
      metric      = "HTTPCode_Target_5XX_Count"
      statistic   = "Sum"
      threshold   = 10
      periods     = 2
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ LoadBalancer = var.alb_arn_suffix, TargetGroup = var.api_target_group_suffix })
    }
    api-unhealthy = {
      description = "API target group has unhealthy targets (/readyz failing)"
      namespace   = "AWS/ApplicationELB"
      metric      = "UnHealthyHostCount"
      statistic   = "Maximum"
      threshold   = 0
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ LoadBalancer = var.alb_arn_suffix, TargetGroup = var.api_target_group_suffix })
    }
    web-unhealthy = {
      description = "Web target group has unhealthy targets"
      namespace   = "AWS/ApplicationELB"
      metric      = "UnHealthyHostCount"
      statistic   = "Maximum"
      threshold   = 0
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ LoadBalancer = var.alb_arn_suffix, TargetGroup = var.web_target_group_suffix })
    }
    rds-cpu = {
      description = "RDS CPU above 80%"
      namespace   = "AWS/RDS"
      metric      = "CPUUtilization"
      statistic   = "Average"
      threshold   = 80
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "missing"
      dimensions  = tomap({ DBInstanceIdentifier = var.db_instance_id })
    }
    rds-connections = {
      description = "RDS connection count high"
      namespace   = "AWS/RDS"
      metric      = "DatabaseConnections"
      statistic   = "Maximum"
      threshold   = var.db_max_connections_alarm
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "missing"
      dimensions  = tomap({ DBInstanceIdentifier = var.db_instance_id })
    }
    rds-free-storage = {
      description = "RDS free storage below 2 GiB"
      namespace   = "AWS/RDS"
      metric      = "FreeStorageSpace"
      statistic   = "Minimum"
      threshold   = 2147483648
      periods     = 1
      comparison  = "LessThanThreshold"
      missing     = "missing"
      dimensions  = tomap({ DBInstanceIdentifier = var.db_instance_id })
    }
    redis-memory = {
      description = "Redis memory usage above 80%"
      namespace   = "AWS/ElastiCache"
      metric      = "DatabaseMemoryUsagePercentage"
      statistic   = "Maximum"
      threshold   = 80
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "missing"
      dimensions  = tomap({ ReplicationGroupId = var.redis_replication_group })
    }
    worker-not-running = {
      description = "Worker service has no running task (requires Container Insights; otherwise INSUFFICIENT_DATA)"
      namespace   = "ECS/ContainerInsights"
      metric      = "RunningTaskCount"
      statistic   = "Minimum"
      threshold   = 1
      periods     = 3
      comparison  = "LessThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ ClusterName = var.ecs_cluster_name, ServiceName = "${var.name_prefix}-worker" })
    }
    # Placeholder: the worker does not publish this metric yet. Publish OutboxPending (from
    # app_outbox_backlog(), also exposed by /readyz) to this namespace with dimension
    # Environment=<name_prefix> to activate the alarm.
    outbox-backlog = {
      description = "Outbox pending messages above threshold (custom metric placeholder)"
      namespace   = var.outbox_metric_namespace
      metric      = "OutboxPending"
      statistic   = "Maximum"
      threshold   = var.outbox_backlog_threshold
      periods     = 3
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ Environment = var.name_prefix })
    }
    outbox-dead = {
      description = "Outbox dead-lettered messages present (custom metric placeholder)"
      namespace   = var.outbox_metric_namespace
      metric      = "OutboxDead"
      statistic   = "Maximum"
      threshold   = 0
      periods     = 1
      comparison  = "GreaterThanThreshold"
      missing     = "notBreaching"
      dimensions  = tomap({ Environment = var.name_prefix })
    }
  }
}

resource "aws_cloudwatch_metric_alarm" "this" {
  for_each            = local.alarms
  alarm_name          = "${var.name_prefix}-${each.key}"
  alarm_description   = each.value.description
  namespace           = each.value.namespace
  metric_name         = each.value.metric
  statistic           = each.value.statistic
  period              = 300
  evaluation_periods  = each.value.periods
  threshold           = each.value.threshold
  comparison_operator = each.value.comparison
  treat_missing_data  = each.value.missing
  dimensions          = each.value.dimensions
  alarm_actions       = local.actions
  ok_actions          = local.actions
}

output "alarm_topic_arn" { value = aws_sns_topic.alarms.arn }
