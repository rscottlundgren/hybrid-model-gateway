# Fills the request history (history.tf): the gateway's main events go from
# CloudWatch Logs to Firehose, which unpacks them (ADR-0009), converts them
# to Parquet against the Glue table with dots turned into underscores
# (ADR-0010, ADR-0011), and writes one folder per delivery day (ADR-0012).
#
# A record that doesn't fit the schema isn't lost: it goes to errors/ in the
# history bucket, and Firehose logs why to its own log group.

resource "aws_cloudwatch_log_group" "firehose" {
  name              = "/${var.project}/firehose"
  retention_in_days = 14
}

resource "aws_cloudwatch_log_stream" "firehose" {
  name           = "s3-delivery"
  log_group_name = aws_cloudwatch_log_group.firehose.name
}

# --- What Firehose may do ----------------------------------------------------

resource "aws_iam_role" "firehose" {
  name = "${var.project}-firehose"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "firehose.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = { StringEquals = { "sts:ExternalId" = data.aws_caller_identity.current.account_id } }
    }]
  })
}

resource "aws_iam_role_policy" "firehose" {
  name = "deliver-history"
  role = aws_iam_role.firehose.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid    = "WriteHistory"
        Effect = "Allow"
        Action = ["s3:AbortMultipartUpload", "s3:GetBucketLocation", "s3:GetObject",
        "s3:ListBucket", "s3:ListBucketMultipartUploads", "s3:PutObject"]
        Resource = [aws_s3_bucket.history["history"].arn, "${aws_s3_bucket.history["history"].arn}/*"]
      },
      {
        Sid    = "ReadSchema"
        Effect = "Allow"
        Action = ["glue:GetTable", "glue:GetTableVersion", "glue:GetTableVersions"]
        Resource = [
          "arn:aws:glue:${var.region}:${data.aws_caller_identity.current.account_id}:catalog",
          aws_glue_catalog_database.history.arn,
          aws_glue_catalog_table.requests.arn,
        ]
      },
      {
        Sid      = "LogDeliveryErrors"
        Effect   = "Allow"
        Action   = ["logs:PutLogEvents"]
        Resource = "${aws_cloudwatch_log_group.firehose.arn}:*"
      },
    ]
  })
}

# --- The stream ----------------------------------------------------------------

resource "aws_kinesis_firehose_delivery_stream" "history" {
  name        = "${var.project}-history"
  destination = "extended_s3"

  extended_s3_configuration {
    role_arn   = aws_iam_role.firehose.arn
    bucket_arn = aws_s3_bucket.history["history"].arn

    # The same folder layout the table's projection template reads.
    prefix              = "${local.history_prefix}dt=!{timestamp:yyyy-MM-dd}/"
    error_output_prefix = "errors/!{firehose:error-output-type}/dt=!{timestamp:yyyy-MM-dd}/"

    # Format conversion requires buffers of at least 64 MB; at this volume
    # the interval decides, so files arrive about a minute after requests.
    buffering_size     = 64
    buffering_interval = 60
    # Parquet compresses itself (Snappy, below).
    compression_format = "UNCOMPRESSED"

    # ADR-0009: CloudWatch Logs sends gzipped batches in an envelope. These
    # unzip them and keep each event's message, the main event's JSON.
    processing_configuration {
      enabled = true
      processors {
        type = "Decompression"
        parameters {
          parameter_name  = "CompressionFormat"
          parameter_value = "GZIP"
        }
      }
      processors {
        type = "CloudWatchLogProcessing"
        parameters {
          parameter_name  = "DataMessageExtraction"
          parameter_value = "true"
        }
      }
    }

    # ADR-0010 and ADR-0011: read the JSON with dots turned into
    # underscores, write Parquet with the Glue table's schema.
    data_format_conversion_configuration {
      input_format_configuration {
        deserializer {
          open_x_json_ser_de {
            convert_dots_in_json_keys_to_underscores = true
            case_insensitive                         = true
          }
        }
      }
      output_format_configuration {
        serializer {
          parquet_ser_de {
            compression = "SNAPPY"
          }
        }
      }
      schema_configuration {
        role_arn      = aws_iam_role.firehose.arn
        database_name = aws_glue_catalog_database.history.name
        table_name    = aws_glue_catalog_table.requests.name
        region        = var.region
      }
    }

    cloudwatch_logging_options {
      enabled         = true
      log_group_name  = aws_cloudwatch_log_group.firehose.name
      log_stream_name = aws_cloudwatch_log_stream.firehose.name
    }
  }
}

# --- The feed: main events, except health checks ----------------------------
#
# The load balancer checks /healthz every 15 s per target, thousands of rows
# a day that answer no question. Everything else is kept, including refused
# requests (the internet's scanners are part of the history).

resource "aws_iam_role" "logs_to_firehose" {
  name = "${var.project}-logs-to-firehose"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "logs.amazonaws.com" }
      Action    = "sts:AssumeRole"
      Condition = { StringLike = { "aws:SourceArn" = "arn:aws:logs:${var.region}:${data.aws_caller_identity.current.account_id}:*" } }
    }]
  })
}

resource "aws_iam_role_policy" "logs_to_firehose" {
  name = "put-to-history-stream"
  role = aws_iam_role.logs_to_firehose.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["firehose:PutRecord", "firehose:PutRecordBatch"]
      Resource = aws_kinesis_firehose_delivery_stream.history.arn
    }]
  })
}

resource "aws_cloudwatch_log_subscription_filter" "history" {
  name            = "${var.project}-history"
  log_group_name  = aws_cloudwatch_log_group.gateway.name
  filter_pattern  = "{ $.main IS TRUE && $.['url.path'] != \"/healthz\" }"
  destination_arn = aws_kinesis_firehose_delivery_stream.history.arn
  role_arn        = aws_iam_role.logs_to_firehose.arn
}
