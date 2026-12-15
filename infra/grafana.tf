# Grafana at grafana.hmg.studioelif.dev (issue #7, ADR-0014): one page over
# CloudWatch, the Athena history and X-Ray.
#
#   internet ──HTTPS──▶ ALB ──(Host: grafana.…)──▶ Grafana task :3000 ──▶ EFS (its own state)
#
# The image (grafana/) carries the plugins, data sources and dashboards, so
# the task downloads nothing and Grafana's configuration lives in git. EFS
# keeps what Grafana stores itself (users, the shared-dashboard link)
# across restarts. The admin password is generated into Secrets Manager
# without passing through Terraform state.

locals {
  grafana_domain    = "grafana.${local.domain}"
  grafana_image_tag = var.grafana_image_tag != "" ? var.grafana_image_tag : data.aws_ecr_image.grafana_latest[0].image_tags[0]
}

# --- Image ---------------------------------------------------------------

resource "aws_ecr_repository" "grafana" {
  name                 = "${var.project}/grafana"
  image_tag_mutability = "IMMUTABLE"
  image_scanning_configuration {
    scan_on_push = true
  }
  encryption_configuration {
    encryption_type = "AES256"
  }
}

resource "aws_ecr_lifecycle_policy" "grafana" {
  repository = aws_ecr_repository.grafana.name
  policy = jsonencode({
    rules = [{
      rulePriority = 1
      description  = "Keep the 5 most recent images"
      selection    = { tagStatus = "any", countType = "imageCountMoreThan", countNumber = 5 }
      action       = { type = "expire" }
    }]
  })
}

data "aws_ecr_image" "grafana_latest" {
  count           = var.grafana_image_tag == "" ? 1 : 0
  repository_name = aws_ecr_repository.grafana.name
  most_recent     = true
}

# --- Admin password --------------------------------------------------------
#
# Generated as an ephemeral value and written write-only, so it is in
# Secrets Manager and nowhere in Terraform state. Grafana reads it only when
# it first creates its database; to change it later, use `grafana cli admin
# reset-admin-password` in the task. Read it with
#   aws secretsmanager get-secret-value --secret-id hybrid-model-gateway/grafana-admin

ephemeral "random_password" "grafana_admin" {
  length  = 32
  special = false
}

resource "aws_secretsmanager_secret" "grafana_admin" {
  name                    = "${var.project}/grafana-admin"
  description             = "Grafana's admin password (user admin)."
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "grafana_admin" {
  secret_id                = aws_secretsmanager_secret.grafana_admin.id
  secret_string_wo         = ephemeral.random_password.grafana_admin.result
  secret_string_wo_version = 1
}

# ECS reads the secret when it starts the task, with the execution role.
resource "aws_iam_role_policy" "ecs_execution_grafana_secret" {
  name = "read-grafana-admin-secret"
  role = aws_iam_role.ecs_execution.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["secretsmanager:GetSecretValue"]
      Resource = aws_secretsmanager_secret.grafana_admin.arn
    }]
  })
}

# --- Network -----------------------------------------------------------------

resource "aws_security_group" "grafana" {
  name        = "${var.project}-grafana"
  description = "Grafana tasks: from the load balancer only"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "${var.project}-grafana" }
}

resource "aws_vpc_security_group_ingress_rule" "grafana_from_alb" {
  security_group_id            = aws_security_group.grafana.id
  description                  = "From the load balancer"
  ip_protocol                  = "tcp"
  from_port                    = 3000
  to_port                      = 3000
  referenced_security_group_id = aws_security_group.alb.id
}

resource "aws_vpc_security_group_egress_rule" "grafana_all" {
  security_group_id = aws_security_group.grafana.id
  description       = "AWS APIs (CloudWatch, Athena, X-Ray, S3) and EFS"
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "alb_to_grafana" {
  security_group_id            = aws_security_group.alb.id
  description                  = "To Grafana"
  ip_protocol                  = "tcp"
  from_port                    = 3000
  to_port                      = 3000
  referenced_security_group_id = aws_security_group.grafana.id
}

# --- Grafana's own state on EFS ------------------------------------------------

resource "aws_efs_file_system" "grafana" {
  encrypted        = true
  performance_mode = "generalPurpose"
  throughput_mode  = "elastic"
  tags             = { Name = "${var.project}-grafana" }
}

resource "aws_security_group" "grafana_efs" {
  name        = "${var.project}-grafana-efs"
  description = "Grafana EFS: NFS from Grafana tasks only"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "${var.project}-grafana-efs" }
}

resource "aws_vpc_security_group_ingress_rule" "grafana_efs_nfs" {
  security_group_id            = aws_security_group.grafana_efs.id
  description                  = "NFS from Grafana"
  ip_protocol                  = "tcp"
  from_port                    = 2049
  to_port                      = 2049
  referenced_security_group_id = aws_security_group.grafana.id
}

resource "aws_efs_mount_target" "grafana" {
  count           = length(aws_subnet.private)
  file_system_id  = aws_efs_file_system.grafana.id
  subnet_id       = aws_subnet.private[count.index].id
  security_groups = [aws_security_group.grafana_efs.id]
}

# Grafana runs as uid 472; the access point gives it its own directory.
resource "aws_efs_access_point" "grafana" {
  file_system_id = aws_efs_file_system.grafana.id
  posix_user {
    uid = 472
    gid = 0
  }
  root_directory {
    path = "/grafana"
    creation_info {
      owner_uid   = 472
      owner_gid   = 0
      permissions = "0750"
    }
  }
}

# --- What Grafana may do ---------------------------------------------------------
#
# Mount its EFS, and read: CloudWatch metrics and alarms, Logs Insights over
# this project's log groups, the Athena history, and X-Ray traces. Athena
# needs to write query results to the results bucket; nothing else is
# written anywhere. Metric and trace reads can't be scoped to a namespace or
# service in IAM, so those are account-wide, read-only.

resource "aws_iam_role" "grafana_task" {
  name = "${var.project}-grafana-task"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = { StringEquals = { "aws:SourceAccount" = data.aws_caller_identity.current.account_id } }
    }]
  })
}

resource "aws_iam_role_policy" "grafana_efs" {
  name = "mount-grafana-efs"
  role = aws_iam_role.grafana_task.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = ["elasticfilesystem:ClientMount", "elasticfilesystem:ClientWrite"]
      Resource  = aws_efs_file_system.grafana.arn
      Condition = { StringEquals = { "elasticfilesystem:AccessPointArn" = aws_efs_access_point.grafana.arn } }
    }]
  })
}

resource "aws_iam_role_policy" "grafana_read" {
  name = "read-observability-data"
  role = aws_iam_role.grafana_task.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "Metrics"
        Effect = "Allow"
        Action = ["cloudwatch:DescribeAlarms", "cloudwatch:DescribeAlarmHistory", "cloudwatch:DescribeAlarmsForMetric",
          "cloudwatch:GetMetricData", "cloudwatch:GetMetricStatistics", "cloudwatch:ListMetrics",
        "ec2:DescribeRegions", "logs:DescribeLogGroups", "logs:GetQueryResults", "logs:StopQuery"]
        Resource = "*"
      },
      {
        Sid      = "ProjectLogs"
        Effect   = "Allow"
        Action   = ["logs:StartQuery", "logs:GetLogGroupFields", "logs:GetLogEvents", "logs:FilterLogEvents"]
        Resource = "arn:aws:logs:${var.region}:${data.aws_caller_identity.current.account_id}:log-group:/${var.project}/*"
      },
      {
        Sid    = "Traces"
        Effect = "Allow"
        Action = ["xray:BatchGetTraces", "xray:GetTraceSummaries", "xray:GetTraceGraph", "xray:GetServiceGraph",
        "xray:GetTimeSeriesServiceStatistics", "xray:GetInsightSummaries", "xray:GetGroups", "xray:GetGroup"]
        Resource = "*"
      },
      {
        Sid      = "AthenaList"
        Effect   = "Allow"
        Action   = ["athena:ListWorkGroups", "athena:ListDataCatalogs", "athena:ListDatabases", "athena:ListTableMetadata", "athena:GetTableMetadata", "athena:GetDataCatalog"]
        Resource = "*"
      },
      {
        Sid    = "AthenaQueries"
        Effect = "Allow"
        Action = ["athena:GetWorkGroup", "athena:StartQueryExecution", "athena:GetQueryExecution",
        "athena:GetQueryResults", "athena:StopQueryExecution"]
        Resource = aws_athena_workgroup.history.arn
      },
      {
        Sid    = "HistoryCatalog"
        Effect = "Allow"
        Action = ["glue:GetDatabase", "glue:GetDatabases", "glue:GetTable", "glue:GetTables", "glue:GetPartition", "glue:GetPartitions"]
        Resource = [
          "arn:aws:glue:${var.region}:${data.aws_caller_identity.current.account_id}:catalog",
          aws_glue_catalog_database.history.arn,
          "arn:aws:glue:${var.region}:${data.aws_caller_identity.current.account_id}:table/${aws_glue_catalog_database.history.name}/*",
        ]
      },
      {
        Sid      = "ReadHistory"
        Effect   = "Allow"
        Action   = ["s3:GetObject", "s3:ListBucket", "s3:GetBucketLocation"]
        Resource = [aws_s3_bucket.history["history"].arn, "${aws_s3_bucket.history["history"].arn}/*"]
      },
      {
        Sid    = "WriteQueryResults"
        Effect = "Allow"
        Action = ["s3:GetObject", "s3:PutObject", "s3:ListBucket", "s3:GetBucketLocation",
        "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"]
        Resource = [aws_s3_bucket.history["results"].arn, "${aws_s3_bucket.history["results"].arn}/*"]
      },
    ]
  })
}

# --- The service -------------------------------------------------------------------

resource "aws_cloudwatch_log_group" "grafana" {
  name              = "/${var.project}/grafana"
  retention_in_days = 14
}

resource "aws_ecs_task_definition" "grafana" {
  family                   = "${var.project}-grafana"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256
  memory                   = 1024
  execution_role_arn       = aws_iam_role.ecs_execution.arn
  task_role_arn            = aws_iam_role.grafana_task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }

  volume {
    name = "grafana-state"
    efs_volume_configuration {
      file_system_id     = aws_efs_file_system.grafana.id
      transit_encryption = "ENABLED"
      authorization_config {
        access_point_id = aws_efs_access_point.grafana.id
        iam             = "ENABLED"
      }
    }
  }

  container_definitions = jsonencode([{
    name         = "grafana"
    image        = "${aws_ecr_repository.grafana.repository_url}:${local.grafana_image_tag}"
    essential    = true
    portMappings = [{ containerPort = 3000, protocol = "tcp" }]
    mountPoints  = [{ sourceVolume = "grafana-state", containerPath = "/var/lib/grafana" }]
    environment = [
      { name = "GF_SERVER_ROOT_URL", value = "https://${local.grafana_domain}" },
      { name = "GF_SERVER_DOMAIN", value = local.grafana_domain },
      { name = "GF_SECURITY_ADMIN_USER", value = "admin" },
      { name = "GF_SECURITY_COOKIE_SECURE", value = "true" },
      { name = "GF_SECURITY_DISABLE_GRAVATAR", value = "true" },
      { name = "GF_USERS_ALLOW_SIGN_UP", value = "false" },
      { name = "GF_AUTH_ANONYMOUS_ENABLED", value = "false" },
      { name = "GF_ANALYTICS_REPORTING_ENABLED", value = "false" },
      { name = "GF_ANALYTICS_CHECK_FOR_UPDATES", value = "false" },
      { name = "GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES", value = "false" },
      { name = "GF_LOG_MODE", value = "console" },
      { name = "AWS_REGION", value = var.region },
    ]
    secrets = [{ name = "GF_SECURITY_ADMIN_PASSWORD", valueFrom = aws_secretsmanager_secret.grafana_admin.arn }]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.grafana.name
        awslogs-region        = var.region
        awslogs-stream-prefix = "grafana"
      }
    }
  }])
}

resource "aws_lb_target_group" "grafana" {
  name                 = "${var.project}-grafana"
  target_type          = "ip"
  port                 = 3000
  protocol             = "HTTP"
  vpc_id               = aws_vpc.main.id
  deregistration_delay = 15

  health_check {
    path                = "/api/health"
    matcher             = "200"
    interval            = 30
    healthy_threshold   = 2
    unhealthy_threshold = 3
  }
}

# The gateway keeps the listener's default action; only this host name
# goes to Grafana.
resource "aws_lb_listener_rule" "grafana" {
  listener_arn = aws_lb_listener.https.arn
  priority     = 10

  condition {
    host_header {
      values = [local.grafana_domain]
    }
  }

  action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.grafana.arn
  }
}

resource "aws_route53_record" "grafana" {
  zone_id = aws_route53_zone.main.zone_id
  name    = local.grafana_domain
  type    = "A"
  alias {
    name                   = aws_lb.main.dns_name
    zone_id                = aws_lb.main.zone_id
    evaluate_target_health = true
  }
}

resource "aws_ecs_service" "grafana" {
  name            = "grafana"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.grafana.arn
  desired_count   = 1
  launch_type     = "FARGATE"
  # SQLite on EFS: never two Grafanas writing at once.
  deployment_minimum_healthy_percent = 0
  deployment_maximum_percent         = 100

  network_configuration {
    subnets          = aws_subnet.private[*].id
    security_groups  = [aws_security_group.grafana.id]
    assign_public_ip = false
  }

  load_balancer {
    target_group_arn = aws_lb_target_group.grafana.arn
    container_name   = "grafana"
    container_port   = 3000
  }

  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  health_check_grace_period_seconds = 60
  wait_for_steady_state             = true

  depends_on = [aws_lb_listener_rule.grafana, aws_efs_mount_target.grafana]
}
