# The home node's side of the tunnel, as far as AWS is concerned.
#
# The ThinkCentre is a Systems Manager hybrid node (registered by hand on
# 2026-12-12; the role is imported into this stack in a later bundle). Its
# WireGuard setup runs on the node itself, from node/home-wireguard.sh,
# through SSM Run Command. Here are only the pieces AWS holds: where its
# public key goes, and what the node may read and write.

variable "home_ssm_role_name" {
  description = "IAM role the home node uses as a Systems Manager hybrid node."
  type        = string
  default     = "hmg-home-ssm"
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
  role = var.home_ssm_role_name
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
