terraform {
  required_version = ">= 1.7.0"
}

variable "environment" {
  description = "Environment used to name the service."
  type        = string
  default     = "dev"
  nullable    = false

  validation {
    condition     = contains(["dev", "stage", "prod"], var.environment)
    error_message = "Use dev, stage or prod."
  }
}

resource "terraform_data" "service" {
  input = "api-${var.environment}"
}
