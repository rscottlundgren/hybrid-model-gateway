# The hybrid model gateway's AWS side. Resources are added one bundle at a
# time (issue #3): network, DNS and TLS, the WireGuard relay, the gateway
# on ECS, and the API-key table.

provider "aws" {
  region = var.region

  # Every resource is tagged, so the project's resources and costs can be
  # found and swept up together.
  default_tags {
    tags = {
      Project    = var.project
      ManagedBy  = "terraform"
      Repository = "github.com/rscottlundgren/hybrid-model-gateway"
    }
  }
}

data "aws_region" "current" {}
