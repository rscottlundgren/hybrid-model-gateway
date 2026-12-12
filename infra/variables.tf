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
