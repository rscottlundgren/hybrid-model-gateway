# Game day (issue #6): an AWS Fault Injection Service experiment that cuts
# the tunnel to the home node by stopping the WireGuard relay, then starts
# it again. The gateway should notice through its breaker (ADR-0004) and
# send everything to Bedrock; the home-node-down alert should email and
# clear; no client request should fail.
#
#   run:   aws fis start-experiment --experiment-template-id <id>
#          (terraform -chdir=infra output fis_template_id)
#
# Stop condition: the SLO's fast-burn alert. If clients are really being
# hurt, FIS ends the experiment early and still starts the relay again.

locals {
  # How long the tunnel stays down. Long enough for the 3-minute
  # home-node-down alert to fire, short enough to stay cheap ($0.10 per
  # action-minute).
  gameday_outage = "PT5M"
}

resource "aws_cloudwatch_log_group" "fis" {
  name              = "/${var.project}/fis"
  retention_in_days = 30
}

resource "aws_iam_role" "fis" {
  name = "${var.project}-fis"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "fis.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = { StringEquals = { "aws:SourceAccount" = data.aws_caller_identity.current.account_id } }
    }]
  })
}

# The relay, and only the relay: stop and start it. Its root volume is
# encrypted, so starting it needs a KMS grant, made through EC2 only.
resource "aws_iam_role_policy" "fis" {
  name = "stop-and-start-the-relay"
  role = aws_iam_role.fis.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "StopStartRelay"
        Effect   = "Allow"
        Action   = ["ec2:StopInstances", "ec2:StartInstances"]
        Resource = aws_instance.relay.arn
      },
      {
        Sid      = "SeeInstances"
        Effect   = "Allow"
        Action   = ["ec2:DescribeInstances"]
        Resource = "*"
      },
      {
        Sid      = "StartWithEncryptedVolume"
        Effect   = "Allow"
        Action   = ["kms:CreateGrant"]
        Resource = "*"
        Condition = {
          StringEquals = { "kms:ViaService" = "ec2.${var.region}.amazonaws.com" }
          Bool         = { "kms:GrantIsForAWSResource" = "true" }
        }
      },
      {
        Sid    = "LogExperiments"
        Effect = "Allow"
        Action = ["logs:CreateLogDelivery", "logs:PutResourcePolicy", "logs:DescribeResourcePolicies",
        "logs:DescribeLogGroups"]
        Resource = "*"
      },
    ]
  })
}

resource "aws_fis_experiment_template" "gameday" {
  description = "Cut the tunnel: stop the WireGuard relay for 5 minutes, then start it again"
  role_arn    = aws_iam_role.fis.arn

  stop_condition {
    source = "aws:cloudwatch:alarm"
    value  = aws_cloudwatch_composite_alarm.burn["fast"].arn
  }

  action {
    name        = "stop-relay"
    description = "Stop the relay, which cuts the home node's tunnel; FIS starts it again afterwards"
    action_id   = "aws:ec2:stop-instances"

    target {
      key   = "Instances"
      value = "relay"
    }

    parameter {
      key   = "startInstancesAfterDuration"
      value = local.gameday_outage
    }
  }

  target {
    name           = "relay"
    resource_type  = "aws:ec2:instance"
    selection_mode = "ALL"
    resource_arns  = [aws_instance.relay.arn]
  }

  log_configuration {
    log_schema_version = 2
    cloudwatch_logs_configuration {
      log_group_arn = "${aws_cloudwatch_log_group.fis.arn}:*"
    }
  }

  experiment_options {
    account_targeting            = "single-account"
    empty_target_resolution_mode = "fail"
  }

  tags = { Name = "${var.project}-gameday" }
}

output "fis_template_id" {
  description = "The game-day experiment template (issue #6)."
  value       = aws_fis_experiment_template.gameday.id
}
