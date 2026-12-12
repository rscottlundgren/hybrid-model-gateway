# Saved CloudWatch Logs Insights queries over the gateway's main events: the
# questions the wide events exist to answer, one click away in the console
# (CloudWatch -> Logs Insights -> Saved queries -> hybrid-model-gateway/).
#
# Field names with dots need backticks in Logs Insights, and its parser
# rejects ispresent() combined with != in one filter (hence the explicit
# list in auth-refusals). scripts/insights runs any of these from a terminal.

locals {
  # Chat requests that reached a backend (refused ones have none).
  chat     = "filter main and `url.path` = \"/v1/chat/completions\" and ispresent(`hmg.backend`)"
  log_list = [aws_cloudwatch_log_group.gateway.name]

  # Cost isn't on the events (prices change; tokens don't). It's worked out
  # here, at query time, from token counts and Bedrock's list price for the
  # configured model, so a price change is a variable change, not a redeploy.
  # Home rows show what the same tokens would have cost on Bedrock: the
  # saving from answering at home.
  in_price  = var.bedrock_price_per_mtok.input / 1000000
  out_price = var.bedrock_price_per_mtok.output / 1000000

  queries = {
    "traffic-by-route" = <<-Q
      ${local.chat}
      | stats count(*) as requests by `hmg.route.reason` as route, `hmg.backend` as backend
      | sort requests desc
    Q

    "latency-by-backend" = <<-Q
      ${local.chat} and `http.response.status_code` < 500
      | stats count(*) as requests, pct(duration_ms, 50) as p50_ms, pct(duration_ms, 95) as p95_ms
        by `hmg.backend` as backend
    Q

    "time-to-first-token" = <<-Q
      ${local.chat} and ispresent(`hmg.time_to_first_token_ms`)
      | stats count(*) as streamed, pct(`hmg.time_to_first_token_ms`, 50) as p50_ms, pct(`hmg.time_to_first_token_ms`, 95) as p95_ms
        by `hmg.backend` as backend
    Q

    "tokens-and-cost-by-route" = <<-Q
      ${local.chat} and ispresent(`gen_ai.usage.input_tokens`)
      | stats count(*) as requests,
              sum(`gen_ai.usage.input_tokens`) as input_tokens,
              sum(`gen_ai.usage.output_tokens`) as output_tokens
        by `hmg.backend` as backend, `hmg.route.reason` as route
      | fields input_tokens * ${local.in_price} + output_tokens * ${local.out_price} as at_bedrock_prices_usd
      | sort at_bedrock_prices_usd desc
    Q

    "home-model-timings" = <<-Q
      ${local.chat} and `hmg.backend` = "home"
      | stats count(*) as requests,
              max(`hmg.ollama.load_ms`) as max_load_ms,
              avg(`hmg.ollama.prompt_tokens_per_s`) as prompt_tok_s,
              avg(`hmg.ollama.generation_tokens_per_s`) as generation_tok_s
        by bin(1h)
    Q

    "auth-refusals" = <<-Q
      filter main and `hmg.auth.result` in ["missing", "invalid", "revoked", "error"]
      | stats count(*) as refusals by `hmg.auth.result` as auth_result, `url.path` as url_path
      | sort refusals desc
    Q

    "requests-by-api-key" = <<-Q
      ${local.chat} and `hmg.auth.result` = "ok"
      | stats count(*) as requests, sum(`gen_ai.usage.output_tokens`) as output_tokens
        by `hmg.api_key.id` as key_id, `hmg.api_key.owner` as owner
    Q

    "server-errors" = <<-Q
      filter main and `http.response.status_code` >= 500
      | fields @timestamp, `url.path`, `http.response.status_code`, `hmg.backend`, `hmg.route.reason`, trace_id
      | sort @timestamp desc
    Q

    "breaker-transitions" = <<-Q
      filter `event.name` = "hmg.breaker.transition"
      | fields @timestamp, `hmg.breaker.from` as from, `hmg.breaker.to` as to, `hmg.breaker.reason` as reason
      | sort @timestamp desc
    Q
  }
}

resource "aws_cloudwatch_query_definition" "gateway" {
  for_each        = local.queries
  name            = "${var.project}/${each.key}"
  log_group_names = local.log_list
  query_string    = trimspace(each.value)
}
