# The ECS cluster the gateway runs in, and what its tasks share.

resource "aws_ecs_cluster" "main" {
  name = var.project

  setting {
    name  = "containerInsights"
    value = "enabled"
  }
}

resource "aws_ecs_cluster_capacity_providers" "main" {
  cluster_name       = aws_ecs_cluster.main.name
  capacity_providers = ["FARGATE"]

  default_capacity_provider_strategy {
    capacity_provider = "FARGATE"
    weight            = 1
  }
}

resource "aws_cloudwatch_log_group" "ecs" {
  name              = "/${var.project}/ecs"
  retention_in_days = 30
}

# ECS itself uses this role to pull images and write logs; what a task's
# code may do is a separate task role.
resource "aws_iam_role" "ecs_execution" {
  name = "${var.project}-ecs-execution"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "ecs_execution" {
  role       = aws_iam_role.ecs_execution.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

# Tasks in the private subnets. Inbound rules (from the ALB) come with the
# gateway's service; outbound goes everywhere: Bedrock, the tunnel, AWS APIs.
resource "aws_security_group" "tasks" {
  name        = "${var.project}-tasks"
  description = "Gateway tasks in the private subnets"
  vpc_id      = aws_vpc.main.id
  tags        = { Name = "${var.project}-tasks" }
}

resource "aws_vpc_security_group_egress_rule" "tasks_all" {
  security_group_id = aws_security_group.tasks.id
  description       = "Bedrock, AWS APIs, and the home node through the tunnel"
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}
