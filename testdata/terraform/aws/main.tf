# A realistic AWS stack for Infraglass's accuracy tests. scripts/gen-aws-fixtures.sh applies it
# to LocalStack, never to a real account: the endpoint and fake credentials come from the
# environment that script sets, and the provider refuses any account but LocalStack's.
# testdata/fixtures/aws/expected/ lists, by hand, what Infraglass should find in each fixture.

terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    archive = {
      source  = "hashicorp/archive"
      version = "~> 2.4"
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

variable "emulator_unsupported" {
  description = "Add the resources LocalStack's free edition can't create (load balancer, RDS, API Gateway v2). Only the create plan sets it, and that plan is never applied."
  type        = bool
  default     = false
}

variable "table_hash_key" {
  description = "Changing it forces the items table to be replaced."
  type        = string
  default     = "pk"
}

variable "bastion_instance_type" {
  type    = string
  default = "t3.micro"
}

variable "keep_queue" {
  description = "false deletes the jobs queue and its policy."
  type        = bool
  default     = true
}

variable "api_table_actions" {
  type    = list(string)
  default = ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:Query"]
}

data "aws_caller_identity" "current" {}

locals {
  account = data.aws_caller_identity.current.account_id
  extra   = var.emulator_unsupported ? 1 : 0
}

module "network" {
  source = "./modules/network"
  name   = "shop"
  cidr   = "10.40.0.0/16"
}

# ---------- security groups ----------

# Inline rules: HTTPS and HTTP from anywhere, which is expected for a public load balancer.
resource "aws_security_group" "alb" {
  name   = "shop-alb"
  vpc_id = module.network.vpc_id
  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
  ingress {
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# Inline rule: SSH from anywhere.
resource "aws_security_group" "bastion" {
  name   = "shop-bastion"
  vpc_id = module.network.vpc_id
  ingress {
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# Rules as separate resources, in both the current and the older style.
resource "aws_security_group" "web" {
  name   = "shop-web"
  vpc_id = module.network.vpc_id
}

resource "aws_vpc_security_group_ingress_rule" "web_https_v4" {
  security_group_id = aws_security_group.web.id
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_vpc_security_group_ingress_rule" "web_https_v6" {
  security_group_id = aws_security_group.web.id
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv6         = "::/0"
}

resource "aws_vpc_security_group_ingress_rule" "web_admin" {
  security_group_id = aws_security_group.web.id
  ip_protocol       = "tcp"
  from_port         = 8080
  to_port           = 8080
  cidr_ipv4         = "0.0.0.0/0"
}

resource "aws_security_group" "db" {
  name   = "shop-db"
  vpc_id = module.network.vpc_id
}

resource "aws_vpc_security_group_ingress_rule" "db_from_lambda" {
  security_group_id            = aws_security_group.db.id
  ip_protocol                  = "tcp"
  from_port                    = 5432
  to_port                      = 5432
  referenced_security_group_id = module.network.lambda_security_group_id
}

resource "aws_security_group_rule" "db_from_vpc" {
  type              = "ingress"
  security_group_id = aws_security_group.db.id
  protocol          = "tcp"
  from_port         = 5432
  to_port           = 5432
  cidr_blocks       = ["10.40.0.0/16"]
}

# Every protocol and port from anywhere, attached to nothing.
resource "aws_security_group" "debug" {
  name   = "shop-debug"
  vpc_id = module.network.vpc_id
}

resource "aws_vpc_security_group_ingress_rule" "debug_all" {
  security_group_id = aws_security_group.debug.id
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}

# ---------- bastion ----------

data "aws_iam_policy_document" "ec2_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "bastion" {
  name               = "shop-bastion"
  assume_role_policy = data.aws_iam_policy_document.ec2_trust.json
}

resource "aws_iam_role_policy_attachment" "bastion_ssm" {
  role       = aws_iam_role.bastion.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_instance_profile" "bastion" {
  name = "shop-bastion"
  role = aws_iam_role.bastion.name
}

resource "aws_instance" "bastion" {
  # An image LocalStack ships; a real configuration would look one up.
  ami                    = "ami-1e749f67"
  instance_type          = var.bastion_instance_type
  subnet_id              = module.network.public_subnet_ids[0]
  vpc_security_group_ids = [aws_security_group.bastion.id]
  iam_instance_profile   = aws_iam_instance_profile.bastion.name
  tags                   = { Name = "shop-bastion" }
}

# ---------- data ----------

data "aws_iam_policy_document" "key" {
  # The default key policy: the account root, so IAM policies decide access.
  statement {
    sid       = "EnableIAMPolicies"
    actions   = ["kms:*"]
    resources = ["*"]
    principals {
      type        = "AWS"
      identifiers = ["arn:aws:iam::${local.account}:root"]
    }
  }
}

resource "aws_kms_key" "data" {
  description             = "shop data"
  deletion_window_in_days = 7
  policy                  = data.aws_iam_policy_document.key.json
}

resource "aws_kms_alias" "data" {
  name          = "alias/shop-data"
  target_key_id = aws_kms_key.data.key_id
}

resource "aws_dynamodb_table" "items" {
  name             = "shop-items"
  billing_mode     = "PAY_PER_REQUEST"
  hash_key         = var.table_hash_key
  range_key        = "sk"
  stream_enabled   = true
  stream_view_type = "NEW_AND_OLD_IMAGES"

  attribute {
    name = var.table_hash_key
    type = "S"
  }
  attribute {
    name = "sk"
    type = "S"
  }
  attribute {
    name = "status"
    type = "S"
  }
  attribute {
    name = "created_at"
    type = "N"
  }

  global_secondary_index {
    name            = "by_status"
    hash_key        = "status"
    range_key       = "created_at"
    projection_type = "ALL"
  }

  local_secondary_index {
    name            = "by_created"
    range_key       = "created_at"
    projection_type = "KEYS_ONLY"
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

resource "aws_dynamodb_table" "audit" {
  name                        = "shop-audit"
  billing_mode                = "PROVISIONED"
  read_capacity               = 5
  write_capacity              = 5
  hash_key                    = "id"
  deletion_protection_enabled = true

  attribute {
    name = "id"
    type = "S"
  }
}

resource "aws_s3_bucket" "assets" {
  bucket = "shop-assets"
}

# Public read: anyone can fetch objects.
data "aws_iam_policy_document" "assets_public" {
  statement {
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.assets.arn}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
  }
}

resource "aws_s3_bucket_policy" "assets" {
  bucket = aws_s3_bucket.assets.id
  policy = data.aws_iam_policy_document.assets_public.json
}

resource "aws_sqs_queue" "jobs" {
  count = var.keep_queue ? 1 : 0
  name  = "shop-jobs"
}

data "aws_iam_policy_document" "jobs" {
  count = var.keep_queue ? 1 : 0
  statement {
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.jobs[0].arn]
    principals {
      type        = "AWS"
      identifiers = [aws_iam_role.api.arn]
    }
  }
}

resource "aws_sqs_queue_policy" "jobs" {
  count     = var.keep_queue ? 1 : 0
  queue_url = aws_sqs_queue.jobs[0].id
  policy    = data.aws_iam_policy_document.jobs[0].json
}

# ---------- API function ----------

data "aws_iam_policy_document" "lambda_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "api" {
  name               = "shop-api"
  assume_role_policy = data.aws_iam_policy_document.lambda_trust.json
}

data "aws_iam_policy_document" "api" {
  statement {
    sid       = "Items"
    actions   = var.api_table_actions
    resources = [aws_dynamodb_table.items.arn, "${aws_dynamodb_table.items.arn}/index/*"]
  }
  statement {
    sid       = "Assets"
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.assets.arn}/*"]
  }
  statement {
    sid       = "Decrypt"
    actions   = ["kms:Decrypt"]
    resources = [aws_kms_key.data.arn]
  }
}

resource "aws_iam_role_policy" "api" {
  name   = "shop-api"
  role   = aws_iam_role.api.id
  policy = data.aws_iam_policy_document.api.json
}

resource "aws_iam_role_policy_attachment" "api_basic" {
  role       = aws_iam_role.api.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_cloudwatch_log_group" "api" {
  name              = "/aws/lambda/shop-api"
  retention_in_days = 14
}

data "archive_file" "fn" {
  type        = "zip"
  source_file = "${path.module}/src/index.py"
  output_path = "${path.module}/build/fn.zip"
}

resource "aws_lambda_function" "api" {
  function_name    = "shop-api"
  role             = aws_iam_role.api.arn
  runtime          = "python3.12"
  handler          = "index.handler"
  filename         = data.archive_file.fn.output_path
  source_code_hash = data.archive_file.fn.output_base64sha256

  vpc_config {
    subnet_ids         = module.network.private_subnet_ids
    security_group_ids = [module.network.lambda_security_group_id]
  }

  environment {
    variables = {
      TABLE_NAME = aws_dynamodb_table.items.name
      BUCKET     = aws_s3_bucket.assets.bucket
    }
  }

  depends_on = [aws_cloudwatch_log_group.api]
}

# ---------- stream worker: a customer-managed policy attached by ARN ----------

resource "aws_iam_role" "worker" {
  name               = "shop-worker"
  assume_role_policy = data.aws_iam_policy_document.lambda_trust.json
}

data "aws_iam_policy_document" "worker" {
  statement {
    sid       = "ReadStream"
    actions   = ["dynamodb:GetRecords", "dynamodb:GetShardIterator", "dynamodb:DescribeStream", "dynamodb:ListStreams"]
    resources = [aws_dynamodb_table.items.stream_arn]
  }
  statement {
    sid       = "WriteAudit"
    actions   = ["dynamodb:PutItem"]
    resources = [aws_dynamodb_table.audit.arn]
  }
}

resource "aws_iam_policy" "worker" {
  name   = "shop-worker"
  policy = data.aws_iam_policy_document.worker.json
}

resource "aws_iam_role_policy_attachment" "worker" {
  role       = aws_iam_role.worker.name
  policy_arn = aws_iam_policy.worker.arn
}

resource "aws_lambda_function" "worker" {
  function_name    = "shop-worker"
  role             = aws_iam_role.worker.arn
  runtime          = "python3.12"
  handler          = "index.handler"
  filename         = data.archive_file.fn.output_path
  source_code_hash = data.archive_file.fn.output_base64sha256
}

resource "aws_lambda_event_source_mapping" "items_stream" {
  event_source_arn  = aws_dynamodb_table.items.stream_arn
  function_name     = aws_lambda_function.worker.arn
  starting_position = "LATEST"
}

# ---------- CI identities ----------

resource "aws_iam_user" "ci" {
  name = "shop-ci"
}

resource "aws_iam_user_policy_attachment" "ci_admin" {
  user       = aws_iam_user.ci.name
  policy_arn = "arn:aws:iam::aws:policy/AdministratorAccess"
}

resource "aws_iam_access_key" "ci" {
  user = aws_iam_user.ci.name
}

resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
}

data "aws_iam_policy_document" "deploy_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringLike"
      variable = "token.actions.githubusercontent.com:sub"
      values   = ["repo:example/shop:ref:refs/heads/main"]
    }
  }
}

resource "aws_iam_role" "deploy" {
  name               = "shop-deploy"
  assume_role_policy = data.aws_iam_policy_document.deploy_trust.json
}

resource "aws_iam_role_policy_attachment" "deploy_power" {
  role       = aws_iam_role.deploy.name
  policy_arn = "arn:aws:iam::aws:policy/PowerUserAccess"
}

# ---------- patterns from widely used modules ----------

module "roles" {
  source     = "./modules/role"
  for_each   = { reader = "ReadOnlyAccess", auditor = "SecurityAudit" }
  name       = "shop-${each.key}"
  policy_arn = "arn:aws:iam::aws:policy/${each.value}"
}

# Describe and List actions can only be granted on "*": not a finding.
data "aws_iam_policy_document" "describe" {
  statement {
    actions   = ["ec2:Describe*", "s3:ListAllMyBuckets"]
    resources = ["*"]
  }
}

resource "aws_iam_policy" "describe" {
  name   = "shop-describe"
  policy = data.aws_iam_policy_document.describe.json
}

resource "aws_iam_role_policy_attachment" "bastion_describe" {
  role       = aws_iam_role.bastion.name
  policy_arn = aws_iam_policy.describe.arn
}

# SSH from an office prefix list, not from the internet.
resource "aws_ec2_managed_prefix_list" "office" {
  name           = "shop-office"
  address_family = "IPv4"
  max_entries    = 2
  entry {
    cidr = "203.0.113.0/24"
  }
}

resource "aws_vpc_security_group_ingress_rule" "web_ssh_office" {
  security_group_id = aws_security_group.web.id
  ip_protocol       = "tcp"
  from_port         = 22
  to_port           = 22
  prefix_list_id    = aws_ec2_managed_prefix_list.office.id
}

# ---------- secrets ----------

resource "aws_secretsmanager_secret" "ci_key" {
  name = "shop/ci-key"
}

# The generated secret key, which Terraform marks sensitive.
resource "aws_secretsmanager_secret_version" "ci_key" {
  secret_id     = aws_secretsmanager_secret.ci_key.id
  secret_string = aws_iam_access_key.ci.secret
}

# A policy document stored inside a sensitive value. Infraglass must not parse it.
data "aws_iam_policy_document" "hidden" {
  statement {
    actions   = ["*"]
    resources = ["*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
  }
}

resource "aws_secretsmanager_secret" "hidden_policy" {
  name = "shop/hidden-policy"
}

resource "aws_secretsmanager_secret_version" "hidden_policy" {
  secret_id     = aws_secretsmanager_secret.hidden_policy.id
  secret_string = data.aws_iam_policy_document.hidden.json
}

# ---------- only in the create plan (LocalStack's free edition can't create these) ----------

resource "aws_lb" "api" {
  count              = local.extra
  name               = "shop-api"
  load_balancer_type = "application"
  subnets            = module.network.public_subnet_ids
  security_groups    = [aws_security_group.alb.id, aws_security_group.web.id]
}

resource "aws_db_subnet_group" "main" {
  count      = local.extra
  name       = "shop"
  subnet_ids = module.network.private_subnet_ids
}

resource "aws_db_instance" "main" {
  count                       = local.extra
  identifier                  = "shop"
  engine                      = "postgres"
  instance_class              = "db.t4g.micro"
  allocated_storage           = 20
  username                    = "shop"
  manage_master_user_password = true
  db_subnet_group_name        = aws_db_subnet_group.main[0].name
  vpc_security_group_ids      = [aws_security_group.db.id]
  storage_encrypted           = true
  skip_final_snapshot         = true
}

resource "aws_apigatewayv2_api" "http" {
  count         = local.extra
  name          = "shop"
  protocol_type = "HTTP"
}

resource "aws_apigatewayv2_integration" "api" {
  count                  = local.extra
  api_id                 = aws_apigatewayv2_api.http[0].id
  integration_type       = "AWS_PROXY"
  integration_uri        = aws_lambda_function.api.invoke_arn
  payload_format_version = "2.0"
}

resource "aws_lambda_permission" "api" {
  count         = local.extra
  statement_id  = "AllowAPIGateway"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.api.function_name
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.http[0].execution_arn}/*/*"
}

output "bastion_security_group_id" {
  value = aws_security_group.bastion.id
}

output "vpc_id" {
  value = module.network.vpc_id
}
