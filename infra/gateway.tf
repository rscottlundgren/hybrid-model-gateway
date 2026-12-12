# The gateway itself: an ECS Fargate service behind an HTTPS load balancer
# at api.hmg.studioelif.dev.
#
#   internet ──HTTPS──▶ ALB (public subnets) ──HTTP:8080──▶ tasks (private subnets)
#                                                             ├─▶ Bedrock (through the NAT gateway)
#                                                             └─▶ home node (through the relay)

locals {
  api_domain = "api.${local.domain}"
  # The image to run: the tag given, or the most recently pushed one.
  image_tag = var.image_tag != "" ? var.image_tag : data.aws_ecr_image.latest[0].image_tags[0]
}

data "aws_ecr_image" "latest" {
  count           = var.image_tag == "" ? 1 : 0
  repository_name = aws_ecr_repository.gateway.name
  most_recent     = true
}

data "aws_caller_identity" "current" {}

# --- Who may call the API, until the gateway issues its own keys --------
#
# The endpoint is public, and every request can spend Bedrock credits. Until
# the gateway checks hmg_ API keys itself (ADR-0003), the load balancer lets
# a request through only if it carries this one shared token, sent the way
# OpenAI clients send an API key: "Authorization: Bearer <token>". So editors
# and tools need no special setup: the token is their API key.

resource "random_password" "edge_token" {
  length  = 40
  special = false # the ALB header match treats * and ? as wildcards
}

resource "aws_secretsmanager_secret" "edge_token" {
  name                    = "${var.project}/edge-token"
  description             = "Shared API token the ALB requires until per-user keys exist (ADR-0003)."
  recovery_window_in_days = 0 # removable at once on teardown
}

resource "aws_secretsmanager_secret_version" "edge_token" {
  secret_id     = aws_secretsmanager_secret.edge_token.id
  secret_string = random_password.edge_token.result
}

# --- Load balancer -------------------------------------------------------

resource "aws_security_group" "alb" {
  name        = "${var.project}-alb"
  description = "Public HTTPS for the gateway"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "${var.project}-alb" }
}

resource "aws_vpc_security_group_ingress_rule" "alb_https" {
  security_group_id = aws_security_group.alb.id
  description       = "HTTPS from anywhere"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_ingress_rule" "alb_http" {
  security_group_id = aws_security_group.alb.id
  description       = "HTTP from anywhere, redirected to HTTPS"
  ip_protocol       = "tcp"
  from_port         = 80
  to_port           = 80
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_egress_rule" "alb_to_tasks" {
  security_group_id            = aws_security_group.alb.id
  description                  = "To the gateway tasks"
  ip_protocol                  = "tcp"
  from_port                    = 8080
  to_port                      = 8080
  referenced_security_group_id = aws_security_group.tasks.id
}

resource "aws_vpc_security_group_ingress_rule" "tasks_from_alb" {
  security_group_id            = aws_security_group.tasks.id
  description                  = "From the load balancer"
  ip_protocol                  = "tcp"
  from_port                    = 8080
  to_port                      = 8080
  referenced_security_group_id = aws_security_group.alb.id
}

resource "aws_lb" "main" {
  name                       = var.project
  load_balancer_type         = "application"
  internal                   = false
  subnets                    = aws_subnet.public[*].id
  security_groups            = [aws_security_group.alb.id]
  drop_invalid_header_fields = true

  # A streamed answer from the CPU-only home model can pause between
  # tokens and run for minutes; the gateway's own idle timeout (620 s) is
  # longer, so the ALB is the one that closes idle connections (ADR-0002).
  idle_timeout = 600
}

resource "aws_lb_target_group" "gateway" {
  name                 = var.project
  target_type          = "ip"
  port                 = 8080
  protocol             = "HTTP"
  vpc_id               = aws_vpc.main.id
  deregistration_delay = 30

  health_check {
    path                = "/healthz"
    matcher             = "200"
    interval            = 15
    healthy_threshold   = 2
    unhealthy_threshold = 3
  }
}

resource "aws_lb_listener" "http" {
  load_balancer_arn = aws_lb.main.arn
  port              = 80
  protocol          = "HTTP"

  default_action {
    type = "redirect"
    redirect {
      protocol    = "HTTPS"
      port        = "443"
      status_code = "HTTP_301"
    }
  }
}

resource "aws_lb_listener" "https" {
  load_balancer_arn = aws_lb.main.arn
  port              = 443
  protocol          = "HTTPS"
  ssl_policy        = "ELBSecurityPolicy-TLS13-1-2-Res-2021-06"
  certificate_arn   = aws_acm_certificate_validation.main.certificate_arn

  # Without the token: the same error shape an OpenAI client shows for a
  # bad API key.
  default_action {
    type = "fixed-response"
    fixed_response {
      status_code  = "401"
      content_type = "application/json"
      message_body = jsonencode({ error = { message = "missing or invalid API key", type = "invalid_request_error" } })
    }
  }
}

resource "aws_lb_listener_rule" "health" {
  listener_arn = aws_lb_listener.https.arn
  priority     = 10
  condition {
    path_pattern {
      values = ["/healthz"]
    }
  }
  action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.gateway.arn
  }
}

resource "aws_lb_listener_rule" "with_token" {
  listener_arn = aws_lb_listener.https.arn
  priority     = 20
  condition {
    http_header {
      http_header_name = "Authorization"
      values           = ["Bearer ${random_password.edge_token.result}"]
    }
  }
  action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.gateway.arn
  }
}

resource "aws_route53_record" "api" {
  zone_id = aws_route53_zone.main.zone_id
  name    = local.api_domain
  type    = "A"
  alias {
    name                   = aws_lb.main.dns_name
    zone_id                = aws_lb.main.zone_id
    evaluate_target_health = true
  }
}

# --- What the gateway's code may do --------------------------------------

resource "aws_iam_role" "gateway_task" {
  name = "${var.project}-gateway-task"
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

# Bedrock: call the one configured model, through its cross-region
# inference profile and the foundation models it routes to. Nothing else.
resource "aws_iam_role_policy" "gateway_bedrock" {
  name = "invoke-configured-model"
  role = aws_iam_role.gateway_task.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Action = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
      Resource = [
        "arn:aws:bedrock:${var.region}:${data.aws_caller_identity.current.account_id}:inference-profile/${var.bedrock_model}",
        "arn:aws:bedrock:*::foundation-model/${trimprefix(var.bedrock_model, "us.")}",
      ]
    }]
  })
}

# --- The service ---------------------------------------------------------

resource "aws_cloudwatch_log_group" "gateway" {
  name              = "/${var.project}/gateway"
  retention_in_days = 30
}

resource "aws_ecs_task_definition" "gateway" {
  family                   = "${var.project}-gateway"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256
  memory                   = 512
  execution_role_arn       = aws_iam_role.ecs_execution.arn
  task_role_arn            = aws_iam_role.gateway_task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }

  container_definitions = jsonencode([{
    name         = "gateway"
    image        = "${aws_ecr_repository.gateway.repository_url}:${local.image_tag}"
    essential    = true
    portMappings = [{ containerPort = 8080, protocol = "tcp" }]
    # The gateway drains for 25 s on SIGTERM; ECS waits 30 before SIGKILL.
    stopTimeout = 30
    environment = [
      { name = "HMG_ADDR", value = ":8080" },
      { name = "HMG_BEDROCK_MODEL", value = var.bedrock_model },
      { name = "HMG_OLLAMA_URL", value = "http://${local.home_tunnel_ip}:11434" },
      { name = "OTEL_SERVICE_NAME", value = var.project },
      { name = "OTEL_RESOURCE_ATTRIBUTES", value = "service.version=${local.image_tag},deployment.environment.name=aws" },
    ]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.gateway.name
        awslogs-region        = var.region
        awslogs-stream-prefix = "gateway"
      }
    }
  }])
}

resource "aws_ecs_service" "gateway" {
  name            = "gateway"
  cluster         = aws_ecs_cluster.main.id
  task_definition = aws_ecs_task_definition.gateway.arn
  desired_count   = 1
  launch_type     = "FARGATE"

  network_configuration {
    subnets          = aws_subnet.private[*].id
    security_groups  = [aws_security_group.tasks.id]
    assign_public_ip = false
  }

  load_balancer {
    target_group_arn = aws_lb_target_group.gateway.arn
    container_name   = "gateway"
    container_port   = 8080
  }

  # A deploy that never becomes healthy is rolled back on its own.
  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  health_check_grace_period_seconds = 30
  wait_for_steady_state             = true

  depends_on = [aws_lb_listener.https]
}
