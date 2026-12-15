# One page for watching the gateway: the alerts, the SLO, where traffic goes,
# how fast it's answered, what it costs, and how the home node is doing.
#
# The SLO and breaker panels read the metrics from slo.tf and alerts.tf.
# The rest are Logs Insights queries over the main events, like the saved
# queries in queries.tf, so a new question needs no new metric.

locals {
  log_source = "SOURCE '${aws_cloudwatch_log_group.gateway.name}'"

  # Panels are placed on CloudWatch's 24-column grid, top to bottom.
  dashboard_widgets = [
    {
      type = "alarm", x = 0, y = 0, width = 24, height = 3
      properties = {
        title = "Alerts (each one emails when it fires and when it clears)"
        alarms = [
          aws_cloudwatch_composite_alarm.burn["fast"].arn,
          aws_cloudwatch_composite_alarm.burn["slow"].arn,
          aws_cloudwatch_metric_alarm.home_down.arn,
        ]
      }
    },
    {
      type = "metric", x = 0, y = 3, width = 12, height = 6
      properties = {
        title  = "SLO: chat error ratio (5 min) against the burn thresholds"
        region = var.region
        view   = "timeSeries"
        period = 300
        metrics = [
          [{ id = "ratio", expression = "IF(total > 0, errors / total, 0)", label = "error ratio" }],
          [local.slo_namespace, "ChatServerErrors", { id = "errors", stat = "Sum", visible = false }],
          [local.slo_namespace, "ChatRequests", { id = "total", stat = "Sum", visible = false }],
        ]
        yAxis = { left = { min = 0, showUnits = false } }
        annotations = {
          horizontal = [
            { label = "fast burn (14.4x budget)", value = local.burn_windows.fast_short.burn * local.error_budget },
            { label = "slow burn (6x budget)", value = local.burn_windows.slow_short.burn * local.error_budget },
          ]
        }
      }
    },
    {
      type = "metric", x = 12, y = 3, width = 12, height = 6
      properties = {
        title  = "Chat requests and server errors (5 min)"
        region = var.region
        view   = "timeSeries"
        period = 300
        stat   = "Sum"
        metrics = [
          [local.slo_namespace, "ChatRequests", { label = "requests" }],
          [local.slo_namespace, "ChatServerErrors", { label = "server errors", color = "#d62728" }],
        ]
        yAxis = { left = { min = 0, showUnits = false } }
      }
    },
    {
      type = "log", x = 0, y = 9, width = 12, height = 6
      properties = {
        title   = "Where chat requests go: home vs Bedrock"
        region  = var.region
        view    = "timeSeries"
        stacked = true
        query   = "${local.log_source} | ${local.chat} | stats count(*) as requests by bin(5m), `hmg.backend`"
      }
    },
    {
      type = "log", x = 12, y = 9, width = 12, height = 6
      properties = {
        title  = "Latency by backend, p95 (ms)"
        region = var.region
        view   = "timeSeries"
        query  = "${local.log_source} | ${local.chat} and `http.response.status_code` < 500 | stats pct(duration_ms, 95) as p95_ms by bin(5m), `hmg.backend`"
      }
    },
    {
      type = "log", x = 0, y = 15, width = 12, height = 6
      properties = {
        title  = "Tokens and cost at Bedrock prices (home rows: what answering at home saved)"
        region = var.region
        view   = "table"
        query  = "${local.log_source} | ${trimspace(local.queries["tokens-and-cost-by-route"])}"
      }
    },
    {
      type = "log", x = 12, y = 15, width = 12, height = 6
      properties = {
        title  = "Time to first token by backend (streamed requests)"
        region = var.region
        view   = "table"
        query  = "${local.log_source} | ${trimspace(local.queries["time-to-first-token"])}"
      }
    },
    {
      type = "metric", x = 0, y = 21, width = 12, height = 6
      properties = {
        title  = "Home breaker opens per minute (3 minutes in a row: home node down)"
        region = var.region
        view   = "timeSeries"
        period = 60
        stat   = "Sum"
        metrics = [
          [local.slo_namespace, "HomeBreakerOpens", { label = "opens", color = "#ff7f0e" }],
        ]
        yAxis = { left = { min = 0, showUnits = false } }
      }
    },
    {
      type = "log", x = 12, y = 21, width = 12, height = 6
      properties = {
        title  = "Home model generation speed (tokens/s)"
        region = var.region
        view   = "timeSeries"
        query  = "${local.log_source} | ${local.chat} and `hmg.backend` = \"home\" | stats avg(`hmg.ollama.generation_tokens_per_s`) as generation_tok_s by bin(15m)"
      }
    },
    {
      type = "metric", x = 0, y = 27, width = 12, height = 6
      properties = {
        title  = "Home node, from its own collector: load and memory"
        region = var.region
        view   = "timeSeries"
        period = 60
        stat   = "Average"
        metrics = [
          ["${local.slo_namespace}/Home", "system.cpu.load_average.1m", { label = "load (1 min, 8 cores)" }],
          ["${local.slo_namespace}/Home", "system.memory.utilization", "state", "used", { label = "memory used (fraction)", yAxis = "right" }],
        ]
        yAxis = { left = { min = 0, showUnits = false }, right = { min = 0, max = 1, showUnits = false } }
      }
    },
    {
      type = "metric", x = 12, y = 27, width = 12, height = 6
      properties = {
        title  = "Ollama, checked on the node itself (up = 1; if up while the breaker opens, suspect the tunnel)"
        region = var.region
        view   = "timeSeries"
        period = 60
        metrics = [
          ["${local.slo_namespace}/Home", "httpcheck.status", "http.status_class", "2xx", { label = "up", stat = "Minimum" }],
          ["${local.slo_namespace}/Home", "httpcheck.duration", { label = "response ms", stat = "Average", yAxis = "right" }],
        ]
        yAxis = { left = { min = 0, max = 1, showUnits = false }, right = { min = 0, showUnits = false } }
      }
    },
  ]
}

resource "aws_cloudwatch_dashboard" "gateway" {
  dashboard_name = var.project
  dashboard_body = jsonencode({
    start          = "-PT6H"
    periodOverride = "inherit"
    widgets        = local.dashboard_widgets
  })
}
