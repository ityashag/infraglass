# A configuration that uses only Terraform's built-in terraform_data resource, so the
# fixtures can be regenerated offline with no provider and no cloud account.
# The ARNs are made up; 123456789012 is AWS's documented example account.

terraform {
  required_version = ">= 1.4"
}

variable "db_password" {
  type      = string
  sensitive = true
  default   = "not-a-real-password"
}

variable "release" {
  type    = string
  default = "v1"
}

resource "terraform_data" "network" {
  input = {
    id   = "net-0a1b2c3d4e5f"
    cidr = "10.0.0.0/16"
  }
}

resource "terraform_data" "role" {
  input = {
    arn = "arn:aws:iam::123456789012:role/demo-api"
    assume_role_policy = jsonencode({
      Version = "2012-10-17"
      Statement = [{
        Effect    = "Allow"
        Principal = { Service = "lambda.amazonaws.com" }
        Action    = "sts:AssumeRole"
      }]
    })
  }
}

resource "terraform_data" "table" {
  input = {
    arn = "arn:aws:dynamodb:us-east-1:123456789012:table/demo-items"
  }
}

resource "terraform_data" "policy" {
  input = {
    role = terraform_data.role.output.arn
    policy = jsonencode({
      Version = "2012-10-17"
      Statement = [{
        Sid      = "Items"
        Effect   = "Allow"
        Action   = ["dynamodb:GetItem", "dynamodb:PutItem"]
        Resource = terraform_data.table.output.arn
      }]
    })
  }
}

resource "terraform_data" "function" {
  count            = 2
  triggers_replace = [var.release]
  input = {
    role     = terraform_data.role.output.arn
    subnet   = terraform_data.network.output.id
    password = var.db_password
  }

  provisioner "local-exec" {
    command = "sleep 1"
  }
}

module "logs" {
  source = "./modules/logs"
  name   = "demo-api"
}
