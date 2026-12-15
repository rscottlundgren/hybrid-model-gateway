# Saved Athena queries over the request history: the questions that need
# the whole history rather than CloudWatch's last 30 days. They appear in
# the Athena console under the workgroup's saved queries, and
# `scripts/athena --saved NAME` runs one from a terminal.
#
# Cost is worked out here, from token counts and Bedrock's list price for
# the configured model (var.bedrock_price_per_mtok), as in queries.tf. Home
# rows are priced as if Bedrock had answered: that is what home saved.

locals {
  # A successful chat completion with token counts.
  answered = "url_path = '/v1/chat/completions' AND http_response_status_code = 200 AND gen_ai_usage_input_tokens IS NOT NULL"
  # What a row would cost on Bedrock, in US$.
  bedrock_usd = "(gen_ai_usage_input_tokens * ${var.bedrock_price_per_mtok.input} + gen_ai_usage_output_tokens * ${var.bedrock_price_per_mtok.output}) / 1e6"

  history_queries = {
    "savings" = {
      description = "What Bedrock cost, and what answering at home saved, over the whole history."
      sql         = <<-SQL
        SELECT count(*) AS answered,
               count_if(hmg_backend = 'home') AS at_home,
               round(100.0 * count_if(hmg_backend = 'home') / count(*), 1) AS home_pct,
               CAST(sum(CASE WHEN hmg_backend = 'bedrock' THEN ${local.bedrock_usd} ELSE 0 END) AS DECIMAL(12, 4)) AS spent_on_bedrock_usd,
               CAST(sum(CASE WHEN hmg_backend = 'home' THEN ${local.bedrock_usd} ELSE 0 END) AS DECIMAL(12, 4)) AS saved_by_home_usd
        FROM requests
        WHERE ${local.answered}
      SQL
    }

    "cost-by-route" = {
      description = "Requests, tokens and cost at Bedrock prices, by backend and routing reason."
      sql         = <<-SQL
        SELECT hmg_backend AS backend, coalesce(hmg_route_reason, '-') AS route,
               count(*) AS requests,
               sum(gen_ai_usage_input_tokens) AS tokens_in,
               sum(gen_ai_usage_output_tokens) AS tokens_out,
               CAST(sum(${local.bedrock_usd}) AS DECIMAL(12, 4)) AS at_bedrock_prices_usd
        FROM requests
        WHERE ${local.answered}
        GROUP BY 1, 2
        ORDER BY at_bedrock_prices_usd DESC
      SQL
    }

    "latency-by-backend" = {
      description = "Successful chat completions: median and p95 duration, and time to first token for streamed ones, by backend."
      sql         = <<-SQL
        SELECT hmg_backend AS backend, count(*) AS requests,
               round(approx_percentile(duration_ms, 0.5)) AS p50_ms,
               round(approx_percentile(duration_ms, 0.95)) AS p95_ms,
               count(hmg_time_to_first_token_ms) AS streamed,
               round(approx_percentile(hmg_time_to_first_token_ms, 0.5)) AS ttft_p50_ms
        FROM requests
        WHERE url_path = '/v1/chat/completions' AND http_response_status_code = 200
        GROUP BY 1
        ORDER BY requests DESC
      SQL
    }

    "timeline" = {
      description = "Chat requests per 15 minutes by outcome: answered at home, answered by Bedrock, failed."
      sql         = <<-SQL
        SELECT date_format(from_unixtime(floor(to_unixtime(from_iso8601_timestamp("timestamp")) / 900) * 900), '%H:%i') AS utc,
               count_if(http_response_status_code = 200 AND hmg_backend = 'home') AS home,
               count_if(http_response_status_code = 200 AND hmg_backend = 'bedrock') AS bedrock,
               count_if(http_response_status_code >= 500) AS failed,
               count_if(hmg_route_reason IN ('home_unhealthy', 'home_failed_retried') AND http_response_status_code = 200) AS failed_over
        FROM requests
        WHERE url_path = '/v1/chat/completions'
        GROUP BY 1
        ORDER BY 1
      SQL
    }

    "failures" = {
      description = "Server errors by backend, routing reason and cause (error_type)."
      sql         = <<-SQL
        SELECT coalesce(hmg_backend, '-') AS backend, coalesce(hmg_route_reason, '-') AS route,
               http_response_status_code AS status, coalesce(error_type, '-') AS cause, count(*) AS requests
        FROM requests
        WHERE http_response_status_code >= 500
        GROUP BY 1, 2, 3, 4
        ORDER BY requests DESC
      SQL
    }

    "refusals" = {
      description = "Requests refused for their API key, by result, path and client: includes the internet's scanners."
      sql         = <<-SQL
        SELECT hmg_auth_result AS auth, url_path, substr(user_agent_original, 1, 40) AS client, count(*) AS requests
        FROM requests
        WHERE hmg_auth_result IN ('missing', 'invalid', 'revoked', 'error')
        GROUP BY 1, 2, 3
        ORDER BY requests DESC
      SQL
    }

    "what-happened" = {
      description = "Outcomes in plain English (from 2026-12-13): how many requests were served, rerouted, recovered or failed, and why."
      sql         = <<-SQL
        SELECT hmg_outcome AS outcome, coalesce(hmg_route_home_cause, hmg_error_cause, '-') AS cause,
               count(*) AS requests, arbitrary(hmg_explanation) AS example
        FROM requests
        WHERE hmg_outcome IS NOT NULL AND url_path <> '/healthz'
        GROUP BY 1, 2
        ORDER BY requests DESC
      SQL
    }

    "home-model-speed" = {
      description = "The home model's prompt and generation speed per hour (tokens per second)."
      sql         = <<-SQL
        SELECT date_format(date_trunc('hour', from_iso8601_timestamp("timestamp")), '%m-%d %H:00') AS utc_hour,
               count(*) AS requests,
               round(avg(hmg_ollama_prompt_tokens_per_s), 1) AS prompt_tok_s,
               round(avg(hmg_ollama_generation_tokens_per_s), 1) AS generation_tok_s
        FROM requests
        WHERE hmg_backend = 'home' AND hmg_ollama_generation_tokens_per_s IS NOT NULL
        GROUP BY 1
        ORDER BY 1
      SQL
    }
  }
}

resource "aws_athena_named_query" "history" {
  for_each    = local.history_queries
  name        = each.key
  description = each.value.description
  workgroup   = aws_athena_workgroup.history.id
  database    = aws_glue_catalog_database.history.name
  query       = trimspace(each.value.sql)
}
