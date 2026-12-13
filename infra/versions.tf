terraform {
  # 1.10 brought S3-native state locking (use_lockfile), so no DynamoDB
  # lock table is needed; 1.11 brought write-only attributes, which keep the
  # Grafana admin password out of state.
  required_version = ">= 1.11"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.7"
    }
  }

  # The bucket and region come from backend.hcl (git-ignored), written by
  # `make infra-bootstrap`, so the bucket's name never enters history.
  backend "s3" {
    key          = "hybrid-model-gateway/terraform.tfstate"
    use_lockfile = true
    encrypt      = true
  }
}
