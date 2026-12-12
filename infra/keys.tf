# The API-key table (ADR-0003). The gateway issues its own keys: hmg_ plus
# 256 random bits, shown once. Only a SHA-256 hash of each key is stored,
# so the table never holds a usable key. The code that reads it, and the
# task role's permission to, arrive with the API-keys bundle; until then
# the ALB's shared token guards the endpoint (gateway.tf).
#
#   key_hash  (partition key) hex SHA-256 of the key: what a request is checked by
#   key_id    short public ID, logged on the main event instead of the key
#   owner, created_at, token_budget, disabled

resource "aws_dynamodb_table" "api_keys" {
  name         = "${var.project}-api-keys"
  billing_mode = "PAY_PER_REQUEST" # a few reads per minute: on-demand costs nothing worth counting
  hash_key     = "key_hash"

  attribute {
    name = "key_hash"
    type = "S"
  }

  attribute {
    name = "key_id"
    type = "S"
  }

  # Revoking and listing go by the public ID, not the hash.
  global_secondary_index {
    name            = "by-key-id"
    projection_type = "ALL"

    key_schema {
      attribute_name = "key_id"
      key_type       = "HASH"
    }
  }

  # Restore to any second in the last 35 days, if a revoke goes wrong.
  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled = true
  }
}
