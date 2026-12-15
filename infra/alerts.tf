# Where alerts go: one SNS topic, delivered by email.
#
#   SLO fast burn   page-worthy: the month's budget gone in about 2 days
#   SLO slow burn   look today: gone in about 5 days
#   home node down  the breaker keeps opening: traffic is on Bedrock
#
# Each alert emails when it fires and again when it clears.
#
# The address lives in infra/terraform.tfvars (git-ignored), not here, so
# the public repo doesn't hand it to spammers. AWS emails it a confirmation
# link after the first apply; nothing is delivered until someone clicks it.
#
# The topic uses no KMS key: CloudWatch can publish to a topic encrypted
# with the AWS-managed SNS key only through a customer key policy, and the
# alerts carry no data beyond alarm names and states.

resource "aws_sns_topic" "alerts" {
  name = "${var.project}-alerts"
}

resource "aws_sns_topic_subscription" "alerts_email" {
  count = var.alert_email == "" ? 0 : 1

  topic_arn = aws_sns_topic.alerts.arn
  protocol  = "email"
  endpoint  = var.alert_email
}

# The home node is down when its breaker keeps opening. While the node is
# unreachable the breaker reopens after every failed half-open trial (cool-
# down 15 s, so several times a minute); one open on its own is a blip the
# breaker already handled.
resource "aws_cloudwatch_log_metric_filter" "home_breaker_opens" {
  name           = "${var.project}-home-breaker-opens"
  log_group_name = aws_cloudwatch_log_group.gateway.name
  pattern        = "{ $.['event.name'] = \"hmg.breaker.transition\" && $.['hmg.breaker.name'] = \"home\" && $.['hmg.breaker.to'] = \"open\" }"

  metric_transformation {
    namespace     = local.slo_namespace
    name          = "HomeBreakerOpens"
    value         = "1"
    default_value = "0"
    unit          = "Count"
  }
}

resource "aws_cloudwatch_metric_alarm" "home_down" {
  alarm_name          = "${var.project}-home-node-down"
  alarm_description   = "The home breaker opened in each of the last ${local.home_down_minutes} minutes: the home node or its tunnel is down, and all traffic is going to Bedrock (working, but costing money). Check the tunnel and Ollama on the node."
  namespace           = local.slo_namespace
  metric_name         = "HomeBreakerOpens"
  statistic           = "Sum"
  period              = 60
  evaluation_periods  = local.home_down_minutes
  datapoints_to_alarm = local.home_down_minutes
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = 1
  treat_missing_data  = "notBreaching"

  alarm_actions = [aws_sns_topic.alerts.arn]
  ok_actions    = [aws_sns_topic.alerts.arn]
}

locals {
  home_down_minutes = 3
}
