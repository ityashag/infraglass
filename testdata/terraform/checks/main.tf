# Offline configuration for check-result fixtures: built-in terraform_data only.

terraform {
  required_version = ">= 1.5"
}

variable "replicas" {
  type    = number
  default = 2

  validation {
    condition     = var.replicas > 0
    error_message = "replicas must be positive"
  }
}

resource "terraform_data" "app" {
  input = { replicas = var.replicas }

  lifecycle {
    precondition {
      condition     = var.replicas < 10
      error_message = "at most 9 replicas"
    }
  }
}

check "health" {
  assert {
    condition     = terraform_data.app.input.replicas > 3
    error_message = "demo: at least 4 replicas are expected for production"
  }
}
