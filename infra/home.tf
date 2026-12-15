# The home node's side of the tunnel, as far as AWS is concerned.
#
# The ThinkCentre is a Systems Manager hybrid node (registered by hand on
# 2026-12-12; its role is imported below). Its
# WireGuard setup runs on the node itself, from node/home-wireguard.sh,
# through SSM Run Command. Here are only the pieces AWS holds: where its
# public key goes, and what the node may read and write.

# The role the home node acts as. It was created by hand on 2026-12-12, so
# the node could be reached from away before this stack existed, and was
# adopted into this stack (not recreated, which would break the node's
# registration) with import blocks that were removed once applied. In a new
# account, create the role by applying, or adopt an existing one with:
#
#   terraform -chdir=infra import aws_iam_role.home_ssm hmg-home-ssm
#   terraform -chdir=infra import aws_iam_role_policy_attachment.home_ssm_core \
#     hmg-home-ssm/arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore
# The activation that registered the node was single-use and
# has expired, so it is not managed here. The account's "advanced" tier for
# hybrid nodes, which Session Manager needs, is an account setting left
# outside the stack: resetting it on destroy would fail while the node is
# registered.
resource "aws_iam_role" "home_ssm" {
  name        = "hmg-home-ssm"
  description = "Hybrid activation role for the hybrid-model-gateway home node"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "ssm.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "home_ssm_core" {
  role       = aws_iam_role.home_ssm.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

# The home node writes its public key here; the relay reads it to accept
# the node as a peer.
resource "aws_ssm_parameter" "home_public_key" {
  name        = "${local.param_prefix}/home-public-key"
  description = "WireGuard public key of the home node, written by the node itself."
  type        = "String"
  value       = "pending"

  lifecycle {
    ignore_changes = [value]
  }
}

# The home node may publish its own public key and read the relay's.
resource "aws_iam_role_policy" "home_wireguard_keys" {
  name = "wireguard-keys"
  role = aws_iam_role.home_ssm.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["ssm:PutParameter"]
        Resource = aws_ssm_parameter.home_public_key.arn
      },
      {
        Effect   = "Allow"
        Action   = ["ssm:GetParameter"]
        Resource = aws_ssm_parameter.relay_public_key.arn
      },
    ]
  })
}

# The relay reads the home node's key to add it as a peer.
resource "aws_iam_role_policy" "relay_read_home_key" {
  name = "read-home-wireguard-key"
  role = aws_iam_role.relay.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["ssm:GetParameter"]
      Resource = aws_ssm_parameter.home_public_key.arn
    }]
  })
}

# The home node's own metrics (node/home-otel.sh): the collector there
# writes them as embedded-metric-format log events, which CloudWatch turns
# into metrics in HybridModelGateway/Home.
resource "aws_cloudwatch_log_group" "home_metrics" {
  name              = "/${var.project}/home-metrics"
  retention_in_days = 7
}

resource "aws_iam_role_policy" "home_metrics" {
  name = "write-home-metrics"
  role = aws_iam_role.home_ssm.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["logs:PutLogEvents", "logs:CreateLogStream", "logs:DescribeLogStreams"]
      Resource = ["${aws_cloudwatch_log_group.home_metrics.arn}", "${aws_cloudwatch_log_group.home_metrics.arn}:*"]
    }]
  })
}
