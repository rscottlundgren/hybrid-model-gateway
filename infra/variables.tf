variable "region" {
  description = "AWS region for everything except global services."
  type        = string
  default     = "us-east-1"
}

variable "project" {
  description = "Name used in resource names and the Project tag."
  type        = string
  default     = "hybrid-model-gateway"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,30}$", var.project))
    error_message = "project must be 3-31 lowercase letters, digits or hyphens, starting with a letter."
  }
}

variable "vpc_cidr" {
  description = "The VPC's address range. Must not overlap the home network (10.0.0.0/24) or the WireGuard tunnel."
  type        = string
  default     = "10.20.0.0/16"

  validation {
    # A /16 or smaller that isn't in 10.0.x.x can't overlap 10.0.0.0/24.
    condition     = can(cidrhost(var.vpc_cidr, 0)) && tonumber(split("/", var.vpc_cidr)[1]) >= 16 && !startswith(var.vpc_cidr, "10.0.")
    error_message = "vpc_cidr must be a valid /16 or smaller outside 10.0.x.x, so it can't overlap the home network 10.0.0.0/24."
  }
}

variable "parent_domain" {
  description = "The domain this stack takes a subdomain of. Its zone lives in another account."
  type        = string
  default     = "studioelif.dev"
}

variable "subdomain" {
  description = "The subdomain this stack owns: <subdomain>.<parent_domain>."
  type        = string
  default     = "hmg"
}

variable "dns_parent_profile" {
  description = "AWS profile for the parent domain's account, used only to add the delegation record."
  type        = string
  default     = "studio-elif-admin"
}

variable "image_tag" {
  description = "Gateway image tag to run (a commit, from scripts/push-image). Empty: the most recently pushed image."
  type        = string
  default     = ""
}

variable "bedrock_model" {
  description = "Bedrock inference profile behind hmg-bedrock; the task role may invoke only this model."
  type        = string
  default     = "us.anthropic.claude-haiku-4-5-20251001-v1:0"
}

variable "bedrock_price_per_mtok" {
  description = "Bedrock list price for the configured model, US$ per million tokens, used only in cost queries. Claude Haiku 4.5 on-demand as of 2026-12."
  type        = object({ input = number, output = number })
  default     = { input = 1.0, output = 5.0 }
}

variable "alert_email" {
  description = "Address the alerts are emailed to. Set it in infra/terraform.tfvars (git-ignored); empty: alarms change state but nobody is told."
  type        = string
  default     = ""
}

variable "grafana_image_tag" {
  description = "Grafana image tag to run (the tree hash of grafana/, from scripts/push-grafana). Empty: the most recently pushed image."
  type        = string
  default     = ""
}
