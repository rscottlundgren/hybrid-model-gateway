# The request history: every main event, kept as Parquet in S3 and queried
# with Athena (issue #5, ADRs 0009 to 0012).
#
#   gateway logs ──subscription──▶ Firehose ──Parquet──▶ s3://<history>/requests/dt=YYYY-MM-DD/
#                                                              ▲
#                                     Glue table `requests` ───┘ ◀── Athena workgroup
#
# This file holds the storage, the table and the workgroup; the Firehose
# stream that fills them is in firehose.tf.

locals {
  history_db    = "hybrid_model_gateway"
  history_table = "requests"
  # One folder per day the events arrive. Firehose writes this prefix and
  # partition projection reads the same template (ADR-0012), so they are
  # defined once, here.
  history_prefix   = "requests/"
  history_dt_start = "2026-12-12" # the day the gateway went live
}

# Two private buckets: the history itself, and Athena's query results.
# bucket_prefix lets AWS add a unique suffix, so no account ID is in the name.
resource "aws_s3_bucket" "history" {
  for_each      = { history = "hmg-history-", results = "hmg-athena-results-" }
  bucket_prefix = each.value
  # The history can be rebuilt from CloudWatch while it's retained, and the
  # results are disposable, so destroy may empty the buckets.
  force_destroy = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "history" {
  for_each = aws_s3_bucket.history
  bucket   = each.value.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_public_access_block" "history" {
  for_each                = aws_s3_bucket.history
  bucket                  = each.value.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "history" {
  for_each = aws_s3_bucket.history
  bucket   = each.value.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_policy" "history" {
  for_each = aws_s3_bucket.history
  bucket   = each.value.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "DenyInsecureTransport"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:*"
      Resource  = [each.value.arn, "${each.value.arn}/*"]
      Condition = { Bool = { "aws:SecureTransport" = "false" } }
    }]
  })
}

# Query results are scratch: gone after a week. Firehose's rejected records
# (errors/) go after 30 days; the history itself is kept.
resource "aws_s3_bucket_lifecycle_configuration" "history" {
  for_each = aws_s3_bucket.history
  bucket   = each.value.id
  rule {
    id     = each.key == "results" ? "expire-results" : "expire-rejected-records"
    status = "Enabled"
    filter {
      prefix = each.key == "results" ? "" : "errors/"
    }
    expiration {
      days = each.key == "results" ? 7 : 30
    }
  }
}

resource "aws_glue_catalog_database" "history" {
  name        = local.history_db
  description = "The hybrid model gateway's request history (issue #5)."
}

# One row per main event. Columns are the event's fields with dots turned
# into underscores (ADR-0010); a field missing from an event is NULL. The
# schema is fixed here, not inferred: Firehose converts against it
# (ADR-0011), and a field not listed is dropped.
locals {
  history_columns = [
    ["timestamp", "string", "When the request finished (RFC 3339, UTC)"],
    ["severity_text", "string", ""],
    ["severity_number", "int", ""],
    ["message", "string", ""],
    ["main", "boolean", "Always true here: only main events are kept"],
    ["event_name", "string", ""],
    ["trace_id", "string", "OpenTelemetry trace ID (X-Ray: 1-<first 8>-<last 24>)"],
    ["span_id", "string", ""],
    ["error", "boolean", ""],
    ["error_type", "string", "throttled, backend_error, bad_conversation or canceled"],
    ["error_message", "string", ""],
    ["http_request_method", "string", ""],
    ["url_path", "string", ""],
    ["http_route", "string", ""],
    ["http_response_status_code", "int", ""],
    ["http_response_body_size", "bigint", ""],
    ["user_agent_original", "string", ""],
    ["duration_ms", "double", ""],
    ["hmg_auth_result", "string", ""],
    ["hmg_api_key_id", "string", "The key's public ID, never the key"],
    ["hmg_api_key_owner", "string", ""],
    ["gen_ai_operation_name", "string", ""],
    ["gen_ai_provider_name", "string", ""],
    ["gen_ai_request_model", "string", "hmg-auto, hmg-home or hmg-bedrock"],
    ["gen_ai_request_max_tokens", "int", ""],
    ["gen_ai_request_temperature", "double", ""],
    ["gen_ai_response_id", "string", ""],
    ["gen_ai_response_model", "string", "The backend's own model ID"],
    ["gen_ai_response_finish_reasons", "array<string>", ""],
    ["gen_ai_usage_input_tokens", "int", ""],
    ["gen_ai_usage_output_tokens", "int", ""],
    ["hmg_backend", "string", "home or bedrock"],
    ["hmg_breaker_state", "string", ""],
    ["hmg_request_messages", "int", ""],
    ["hmg_request_tools_ignored", "boolean", ""],
    ["hmg_route_reason", "string", ""],
    ["hmg_route_estimated_prompt_tokens", "int", ""],
    ["hmg_route_home_error", "string", ""],
    ["hmg_stream", "boolean", ""],
    ["hmg_time_to_first_token_ms", "double", ""],
    ["hmg_ollama_load_ms", "double", ""],
    ["hmg_ollama_prompt_ms", "double", ""],
    ["hmg_ollama_generation_ms", "double", ""],
    ["hmg_ollama_prompt_tokens_per_s", "double", ""],
    ["hmg_ollama_generation_tokens_per_s", "double", ""],
    # What happened, in plain English (issue #8; present from 2026-12-13).
    ["hmg_outcome", "string", "served, rerouted, recovered, failed, refused or client_left"],
    ["hmg_explanation", "string", "One plain-English sentence"],
    ["hmg_route_home_cause", "string", "Why a home call that was retried failed (closed vocabulary)"],
    ["hmg_error_cause", "string", "Why the error a client got happened (closed vocabulary)"],
  ]
}

resource "aws_glue_catalog_table" "requests" {
  name          = local.history_table
  database_name = aws_glue_catalog_database.history.name
  description   = "One row per gateway request (main event)."
  table_type    = "EXTERNAL_TABLE"

  # Partition projection (ADR-0012): Athena works out the day folders from
  # this description instead of a crawler finding them. dt is the day
  # Firehose delivered the events, which for live traffic is the day they
  # happened; `timestamp` is always the request's own time.
  parameters = {
    classification                = "parquet"
    "projection.enabled"          = "true"
    "projection.dt.type"          = "date"
    "projection.dt.format"        = "yyyy-MM-dd"
    "projection.dt.range"         = "${local.history_dt_start},NOW"
    "projection.dt.interval"      = "1"
    "projection.dt.interval.unit" = "DAYS"
    "storage.location.template"   = "s3://${aws_s3_bucket.history["history"].bucket}/${local.history_prefix}dt=$${dt}/"
  }

  partition_keys {
    name = "dt"
    type = "string"
  }

  storage_descriptor {
    location      = "s3://${aws_s3_bucket.history["history"].bucket}/${local.history_prefix}"
    input_format  = "org.apache.hadoop.hive.ql.io.parquet.MapredParquetInputFormat"
    output_format = "org.apache.hadoop.hive.ql.io.parquet.MapredParquetOutputFormat"

    ser_de_info {
      serialization_library = "org.apache.hadoop.hive.ql.io.parquet.serde.ParquetHiveSerDe"
    }

    dynamic "columns" {
      for_each = local.history_columns
      content {
        name    = columns.value[0]
        type    = columns.value[1]
        comment = columns.value[2]
      }
    }
  }
}

# Queries run in this workgroup: results go to the results bucket, and any
# one query is cut off after scanning 1 GB, so a mistake can't run up a bill
# (the whole history is megabytes).
resource "aws_athena_workgroup" "history" {
  name          = var.project
  description   = "Queries over the request history."
  force_destroy = true

  configuration {
    enforce_workgroup_configuration    = true
    publish_cloudwatch_metrics_enabled = true
    bytes_scanned_cutoff_per_query     = 1073741824

    result_configuration {
      output_location = "s3://${aws_s3_bucket.history["results"].bucket}/"
      encryption_configuration {
        encryption_option = "SSE_S3"
      }
    }
  }
}
