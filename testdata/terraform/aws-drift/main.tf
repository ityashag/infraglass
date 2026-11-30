# Changes made outside the aws/ configuration, the way someone might in the console, so that
# the next plan of aws/ reports drift. scripts/gen-aws-fixtures.sh applies it to LocalStack only.

terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  region                      = "us-east-1"
  allowed_account_ids         = ["000000000000"]
  s3_use_path_style           = true
  skip_credentials_validation = true
  skip_metadata_api_check     = true
}

variable "bastion_security_group_id" {
  type = string
}

variable "vpc_id" {
  type = string
}

# RDP opened to the internet on the bastion's security group.
resource "aws_vpc_security_group_ingress_rule" "rdp" {
  security_group_id = var.bastion_security_group_id
  ip_protocol       = "tcp"
  from_port         = 3389
  to_port           = 3389
  cidr_ipv4         = "0.0.0.0/0"
}

# A tag added by hand.
resource "aws_ec2_tag" "owner" {
  resource_id = var.vpc_id
  key         = "Owner"
  value       = "someone-in-the-console"
}
