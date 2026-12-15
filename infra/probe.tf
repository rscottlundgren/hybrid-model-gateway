# The tunnel probe: a one-shot task that runs where the gateway runs (a
# private subnet, the tasks' security group) and asks the home node's
# Ollama for its version and loaded models. scripts/tunnel-probe runs it
# and prints the result. It proves the whole path, VPC route, relay,
# WireGuard, home firewall, without the gateway, and is kept for
# debugging and the failover demo.

resource "aws_ecs_task_definition" "probe" {
  family                   = "${var.project}-tunnel-probe"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 256
  memory                   = 512
  execution_role_arn       = aws_iam_role.ecs_execution.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "ARM64"
  }

  container_definitions = jsonencode([{
    name      = "probe"
    image     = "public.ecr.aws/docker/library/alpine:3"
    essential = true
    command = ["sh", "-c", join(" ", [
      "echo \"from $(hostname -i) to ${local.home_tunnel_ip}:11434\";",
      "wget -qO- -T 10 http://${local.home_tunnel_ip}:11434/api/version && echo &&",
      "wget -qO- -T 10 http://${local.home_tunnel_ip}:11434/api/ps",
    ])]
    logConfiguration = {
      logDriver = "awslogs"
      options = {
        awslogs-group         = aws_cloudwatch_log_group.ecs.name
        awslogs-region        = var.region
        awslogs-stream-prefix = "probe"
      }
    }
  }])
}
