# The routing SLO (ADR-0008): chat completions answered without a server
# error, 99% over 30 days. 4xx answers count as good (the gateway worked;
# the client got an answer it can act on), and so do requests Bedrock
# answered after the home node failed: the SLO measures what clients get,
# not which backend served them.
#
# Alerting follows the multiwindow, multi-burn-rate pattern (Google SRE
# workbook, ch. 5): an alert needs both a long window (is a lot of budget
# going?) and a short one (is it still going?) above the threshold, so it
# fires on real burns and clears soon after they stop.
#
#   fast  14.4x burn: 2% of the month's budget in 1 h   (1 h and 5 min windows)
#   slow   6x   burn: 5% of the month's budget in 6 h   (6 h and 30 min windows)
#
# The metrics come from the main events through metric filters, so the
# events stay the single source of truth.

locals {
  slo_namespace = "HybridModelGateway"
  slo_target    = 0.99
  error_budget  = 1 - local.slo_target
  chat_selector = "$.main IS TRUE && $.['url.path'] = \"/v1/chat/completions\""
  burn_windows = {
    fast_long  = { period = 3600, burn = 14.4 }
    fast_short = { period = 300, burn = 14.4 }
    slow_long  = { period = 21600, burn = 6 }
    slow_short = { period = 1800, burn = 6 }
  }
}

resource "aws_cloudwatch_log_metric_filter" "chat_requests" {
  name           = "${var.project}-chat-requests"
  log_group_name = aws_cloudwatch_log_group.gateway.name
  pattern        = "{ ${local.chat_selector} }"

  metric_transformation {
    namespace     = local.slo_namespace
    name          = "ChatRequests"
    value         = "1"
    default_value = "0"
    unit          = "Count"
  }
}

resource "aws_cloudwatch_log_metric_filter" "chat_server_errors" {
  name           = "${var.project}-chat-server-errors"
  log_group_name = aws_cloudwatch_log_group.gateway.name
  pattern        = "{ ${local.chat_selector} && $.['http.response.status_code'] >= 500 }"

  metric_transformation {
    namespace     = local.slo_namespace
    name          = "ChatServerErrors"
    value         = "1"
    default_value = "0"
    unit          = "Count"
  }
}

# One alarm per window: the error ratio over that window, compared with
# the burn rate times the budget. With no traffic the ratio is 0.
resource "aws_cloudwatch_metric_alarm" "burn" {
  for_each = local.burn_windows

  alarm_name          = "${var.project}-slo-burn-${replace(each.key, "_", "-")}"
  alarm_description   = "Chat error ratio over ${each.value.period / 60} min above ${each.value.burn}x the error budget (${local.error_budget * 100}%). Part of a ${split("_", each.key)[0]}-burn alert; see the composite alarm."
  comparison_operator = "GreaterThanThreshold"
  threshold           = each.value.burn * local.error_budget
  evaluation_periods  = 1
  treat_missing_data  = "notBreaching"

  metric_query {
    id          = "ratio"
    expression  = "IF(total > 0, errors / total, 0)"
    label       = "Chat error ratio"
    return_data = true
  }

  metric_query {
    id = "errors"
    metric {
      namespace   = local.slo_namespace
      metric_name = "ChatServerErrors"
      period      = each.value.period
      stat        = "Sum"
    }
  }

  metric_query {
    id = "total"
    metric {
      namespace   = local.slo_namespace
      metric_name = "ChatRequests"
      period      = each.value.period
      stat        = "Sum"
    }
  }
}

# The alerts themselves: both windows of a pair must be in alarm.
resource "aws_cloudwatch_composite_alarm" "burn" {
  for_each = { fast = "fast", slow = "slow" }

  alarm_name        = "${var.project}-slo-${each.key}-burn"
  alarm_description = each.key == "fast" ? "Fast burn: at this rate the month's error budget is gone in about 2 days. Page-worthy." : "Slow burn: at this rate the month's error budget is gone in about 5 days. Look today."
  alarm_rule        = "ALARM(\"${aws_cloudwatch_metric_alarm.burn["${each.key}_long"].alarm_name}\") AND ALARM(\"${aws_cloudwatch_metric_alarm.burn["${each.key}_short"].alarm_name}\")"

  alarm_actions = [aws_sns_topic.alerts.arn]
  ok_actions    = [aws_sns_topic.alerts.arn]
}
