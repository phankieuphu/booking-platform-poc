# ECS Fargate: cluster, services (api, web, worker), one-off task definitions (migrate, db-bootstrap),
# IAM roles, and CloudWatch log groups.
#
# Secrets follow docker-compose.yml: MIGRATION_DATABASE_URL is injected only into the migrate task;
# api and worker get DATABASE_URL (hotel_app), and only api gets PLATFORM_DATABASE_URL (hotel_platform).
# Each workload has its own execution role that can read only its own secrets, so the restriction is
# enforced by IAM and not just by the task definition contents.

data "aws_iam_policy_document" "ecs_tasks_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
  }
}

locals {
  metric_namespace = "Hotel/${var.name_prefix}"

  # Secret environment variables per workload: env var name -> Secrets Manager valueFrom.
  task_secrets = {
    api = {
      DATABASE_URL          = var.secret_arns.app_database_url
      PLATFORM_DATABASE_URL = var.secret_arns.platform_database_url
      REDIS_URL             = var.secret_arns.redis_url
    }
    worker = {
      DATABASE_URL = var.secret_arns.app_database_url
      REDIS_URL    = var.secret_arns.redis_url
    }
    web = {}
    migrate = {
      MIGRATION_DATABASE_URL = var.secret_arns.migration_database_url
    }
    db-bootstrap = {
      PGUSER            = "${var.secret_arns.rds_master}:username::"
      PGPASSWORD        = "${var.secret_arns.rds_master}:password::"
      MIGRATOR_PASSWORD = "${var.secret_arns.role_passwords}:migrator_password::"
      APP_PASSWORD      = "${var.secret_arns.role_passwords}:app_password::"
      PLATFORM_PASSWORD = "${var.secret_arns.role_passwords}:platform_password::"
    }
  }

  # Secret ARNs each execution role may read (JSON-key references resolve to the parent secret).
  exec_secret_arns = {
    api          = [var.secret_arns.app_database_url, var.secret_arns.platform_database_url, var.secret_arns.redis_url]
    worker       = [var.secret_arns.app_database_url, var.secret_arns.redis_url]
    web          = []
    migrate      = [var.secret_arns.migration_database_url]
    db-bootstrap = [var.secret_arns.rds_master, var.secret_arns.role_passwords]
  }

  workloads = toset(keys(local.exec_secret_arns))
}

# --- Cluster --------------------------------------------------------------------------------------

resource "aws_ecs_cluster" "this" {
  name = "${var.name_prefix}-cluster"

  setting {
    name  = "containerInsights"
    value = var.enable_container_insights ? "enabled" : "disabled"
  }
}

resource "aws_ecs_cluster_capacity_providers" "this" {
  cluster_name       = aws_ecs_cluster.this.name
  capacity_providers = ["FARGATE", "FARGATE_SPOT"]

  default_capacity_provider_strategy {
    capacity_provider = "FARGATE"
    weight            = 1
  }
}

# Service Connect namespace: web reaches api at http://api:8080 (the web image's build-time rewrite target).
resource "aws_service_discovery_http_namespace" "this" {
  name        = "${var.name_prefix}.internal"
  description = "Service Connect namespace for ${var.name_prefix}"
}

# --- Logs -----------------------------------------------------------------------------------------

resource "aws_cloudwatch_log_group" "this" {
  for_each          = local.workloads
  name              = "/ecs/${var.name_prefix}/${each.value}"
  retention_in_days = var.log_retention
}

# --- IAM: execution roles (pull image, write logs, read this workload's secrets) ------------------

resource "aws_iam_role" "execution" {
  for_each           = local.workloads
  name               = "${var.name_prefix}-${each.value}-exec"
  assume_role_policy = data.aws_iam_policy_document.ecs_tasks_assume.json
}

resource "aws_iam_role_policy_attachment" "execution" {
  for_each   = local.workloads
  role       = aws_iam_role.execution[each.value].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

data "aws_iam_policy_document" "execution_secrets" {
  for_each = { for k, v in local.exec_secret_arns : k => v if length(v) > 0 }

  statement {
    actions   = ["secretsmanager:GetSecretValue"]
    resources = each.value
  }
}

resource "aws_iam_role_policy" "execution_secrets" {
  for_each = data.aws_iam_policy_document.execution_secrets
  name     = "read-own-secrets"
  role     = aws_iam_role.execution[each.key].id
  policy   = each.value.json
}

# --- IAM: task roles (what the application itself may call) --------------------------------------

resource "aws_iam_role" "task" {
  for_each           = local.workloads
  name               = "${var.name_prefix}-${each.value}-task"
  assume_role_policy = data.aws_iam_policy_document.ecs_tasks_assume.json
}

# The worker may publish custom metrics (e.g. OutboxPending) into this environment's namespace only.
data "aws_iam_policy_document" "worker_metrics" {
  statement {
    actions   = ["cloudwatch:PutMetricData"]
    resources = ["*"]
    condition {
      test     = "StringEquals"
      variable = "cloudwatch:namespace"
      values   = [local.metric_namespace]
    }
  }
}

resource "aws_iam_role_policy" "worker_metrics" {
  name   = "put-metrics"
  role   = aws_iam_role.task["worker"].id
  policy = data.aws_iam_policy_document.worker_metrics.json
}

data "aws_iam_policy_document" "exec_command" {
  statement {
    actions = [
      "ssmmessages:CreateControlChannel",
      "ssmmessages:CreateDataChannel",
      "ssmmessages:OpenControlChannel",
      "ssmmessages:OpenDataChannel",
    ]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "exec_command" {
  for_each = var.enable_execute_command ? toset(["api", "web", "worker"]) : toset([])
  name     = "ecs-exec"
  role     = aws_iam_role.task[each.value].id
  policy   = data.aws_iam_policy_document.exec_command.json
}

# --- Task definitions -----------------------------------------------------------------------------

locals {
  log_config = {
    for w in local.workloads : w => {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.this[w].name
        awslogs-region        = var.aws_region
        awslogs-stream-prefix = w
      }
    }
  }

  secrets_list = {
    for w, m in local.task_secrets : w => [for k, v in m : { name = k, valueFrom = v }]
  }

  bootstrap_script = <<-EOT
    set -eu
    printf '%s' "$INIT_SQL" > /tmp/db-init.sql
    psql -v ON_ERROR_STOP=1 -d postgres \
      -v migrator_password="$MIGRATOR_PASSWORD" -v app_password="$APP_PASSWORD" \
      -v platform_password="$PLATFORM_PASSWORD" -f /tmp/db-init.sql
    # The RDS master is not a true superuser: it needs membership to create a database owned by hotel_migrator.
    psql -v ON_ERROR_STOP=1 -d postgres -c "GRANT hotel_migrator TO CURRENT_USER"
    if ! psql -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname = '$DB_NAME'" | grep -q 1; then
      psql -v ON_ERROR_STOP=1 -d postgres -c "CREATE DATABASE \"$DB_NAME\" OWNER hotel_migrator"
    fi
    psql -v ON_ERROR_STOP=1 -d "$DB_NAME" -c "CREATE EXTENSION IF NOT EXISTS btree_gist"
    echo "bootstrap complete"
  EOT

  containers = {
    api = {
      name         = "api"
      image        = var.backend_image
      essential    = true
      command      = ["api"]
      stopTimeout  = 30
      portMappings = [{ name = "api", containerPort = 8080, protocol = "tcp", appProtocol = "http" }]
      environment = [
        { name = "HTTP_ADDR", value = ":8080" },
        { name = "LOG_LEVEL", value = var.log_level },
        { name = "COOKIE_SECURE", value = "true" },
      ]
      secrets          = local.secrets_list["api"]
      logConfiguration = local.log_config["api"]
      healthCheck = {
        command     = ["CMD-SHELL", "wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1"]
        interval    = 15
        timeout     = 5
        retries     = 3
        startPeriod = 20
      }
    }
    worker = {
      name             = "worker"
      image            = var.backend_image
      essential        = true
      command          = ["worker"]
      stopTimeout      = 60
      environment      = [{ name = "LOG_LEVEL", value = var.log_level }]
      secrets          = local.secrets_list["worker"]
      logConfiguration = local.log_config["worker"]
    }
    web = {
      name         = "web"
      image        = var.web_image
      essential    = true
      stopTimeout  = 30
      portMappings = [{ name = "web", containerPort = 3000, protocol = "tcp", appProtocol = "http" }]
      environment = [
        { name = "PORT", value = "3000" },
        { name = "HOSTNAME", value = "0.0.0.0" },
        { name = "API_INTERNAL_ORIGIN", value = "http://api:8080" },
      ]
      secrets          = []
      logConfiguration = local.log_config["web"]
      healthCheck = {
        command     = ["CMD-SHELL", "wget -qO- http://127.0.0.1:3000/ >/dev/null || exit 1"]
        interval    = 15
        timeout     = 5
        retries     = 3
        startPeriod = 20
      }
    }
    migrate = {
      name             = "migrate"
      image            = var.backend_image
      essential        = true
      command          = ["migrate", "up"]
      environment      = [{ name = "LOG_LEVEL", value = var.log_level }]
      secrets          = local.secrets_list["migrate"]
      logConfiguration = local.log_config["migrate"]
    }
    db-bootstrap = {
      name      = "db-bootstrap"
      image     = "public.ecr.aws/docker/library/postgres:17-alpine"
      essential = true
      command   = ["sh", "-c", local.bootstrap_script]
      environment = [
        { name = "PGHOST", value = var.db_host },
        { name = "PGSSLMODE", value = "require" },
        { name = "DB_NAME", value = var.db_name },
        { name = "INIT_SQL", value = var.db_init_sql },
      ]
      secrets          = local.secrets_list["db-bootstrap"]
      logConfiguration = local.log_config["db-bootstrap"]
    }
  }

  sizing = {
    api          = var.services.api
    web          = var.services.web
    worker       = var.services.worker
    migrate      = var.migrate_task
    db-bootstrap = { cpu = 256, memory = 512 }
  }
}

resource "aws_ecs_task_definition" "this" {
  for_each                 = local.workloads
  family                   = "${var.name_prefix}-${each.value}"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = tostring(local.sizing[each.value].cpu)
  memory                   = tostring(local.sizing[each.value].memory)
  execution_role_arn       = aws_iam_role.execution[each.value].arn
  task_role_arn            = aws_iam_role.task[each.value].arn
  container_definitions    = jsonencode([local.containers[each.value]])

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }
}

# --- Services -------------------------------------------------------------------------------------

locals {
  services = {
    api = {
      target_group_arn = var.api_target_group_arn
      container_port   = 8080
      spot             = false
    }
    web = {
      target_group_arn = var.web_target_group_arn
      container_port   = 3000
      spot             = false
    }
    worker = {
      target_group_arn = null
      container_port   = null
      spot             = var.use_fargate_spot
    }
  }
}

resource "aws_ecs_service" "this" {
  for_each               = local.services
  name                   = "${var.name_prefix}-${each.key}"
  cluster                = aws_ecs_cluster.this.id
  task_definition        = aws_ecs_task_definition.this[each.key].arn
  desired_count          = var.services[each.key].desired_count
  enable_execute_command = var.enable_execute_command
  propagate_tags         = "SERVICE"

  deployment_minimum_healthy_percent = 100
  deployment_maximum_percent         = 200
  health_check_grace_period_seconds  = each.value.target_group_arn == null ? null : 60

  capacity_provider_strategy {
    capacity_provider = each.value.spot ? "FARGATE_SPOT" : "FARGATE"
    weight            = 1
  }

  # Failed rollouts (tasks never pass /readyz or the container health check) roll back automatically.
  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  network_configuration {
    subnets          = var.private_subnet_ids
    security_groups  = [var.security_group_ids[each.key]]
    assign_public_ip = false
  }

  dynamic "load_balancer" {
    for_each = each.value.target_group_arn == null ? [] : [1]
    content {
      target_group_arn = each.value.target_group_arn
      container_name   = each.key
      container_port   = each.value.container_port
    }
  }

  # api publishes itself as "api:8080"; web is a client only; worker does not use Service Connect.
  dynamic "service_connect_configuration" {
    for_each = each.key == "worker" ? [] : [1]
    content {
      enabled   = true
      namespace = aws_service_discovery_http_namespace.this.arn

      dynamic "service" {
        for_each = each.key == "api" ? [1] : []
        content {
          port_name      = "api"
          discovery_name = "api"
          client_alias {
            port     = 8080
            dns_name = "api"
          }
        }
      }
    }
  }

  # CI/CD registers new task definition revisions; autoscaling owns desired_count.
  lifecycle {
    ignore_changes = [task_definition, desired_count]
  }

  depends_on = [aws_ecs_cluster_capacity_providers.this]
}

# --- Autoscaling (production addition) ------------------------------------------------------------

resource "aws_appautoscaling_target" "this" {
  for_each           = var.autoscaling.enabled ? toset(["api", "web"]) : toset([])
  service_namespace  = "ecs"
  scalable_dimension = "ecs:service:DesiredCount"
  resource_id        = "service/${aws_ecs_cluster.this.name}/${aws_ecs_service.this[each.value].name}"
  min_capacity       = var.autoscaling.min_capacity
  max_capacity       = var.autoscaling.max_capacity
}

resource "aws_appautoscaling_policy" "cpu" {
  for_each           = aws_appautoscaling_target.this
  name               = "${var.name_prefix}-${each.key}-cpu"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = each.value.service_namespace
  scalable_dimension = each.value.scalable_dimension
  resource_id        = each.value.resource_id

  target_tracking_scaling_policy_configuration {
    target_value       = var.autoscaling.cpu_target_pct
    scale_in_cooldown  = 300
    scale_out_cooldown = 60
    predefined_metric_specification {
      predefined_metric_type = "ECSServiceAverageCPUUtilization"
    }
  }
}
