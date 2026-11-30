# A two-zone VPC: public subnets behind an internet gateway, private subnets behind a NAT gateway.

variable "name" {
  type = string
}

variable "cidr" {
  type = string
}

locals {
  zones = ["us-east-1a", "us-east-1b"]
  # Passing the VPC ID through a local, as terraform-aws-vpc does. Plans don't include locals.
  vpc_id = try(aws_vpc.main.id, "")
}

resource "aws_vpc" "main" {
  cidr_block           = var.cidr
  enable_dns_support   = true
  enable_dns_hostnames = true
  tags                 = { Name = var.name }
}

resource "aws_subnet" "public" {
  count                   = 2
  vpc_id                  = local.vpc_id
  cidr_block              = cidrsubnet(var.cidr, 8, 10 + count.index)
  availability_zone       = local.zones[count.index]
  map_public_ip_on_launch = true
  tags                    = { Name = "${var.name}-public-${count.index}" }
}

resource "aws_subnet" "private" {
  count             = 2
  vpc_id            = local.vpc_id
  cidr_block        = cidrsubnet(var.cidr, 8, 20 + count.index)
  availability_zone = local.zones[count.index]
  tags              = { Name = "${var.name}-private-${count.index}" }
}

resource "aws_internet_gateway" "main" {
  vpc_id = local.vpc_id
}

resource "aws_eip" "nat" {
  domain = "vpc"
}

resource "aws_nat_gateway" "main" {
  allocation_id = aws_eip.nat.id
  subnet_id     = aws_subnet.public[0].id
}

# Inline route on the public table.
resource "aws_route_table" "public" {
  vpc_id = local.vpc_id
  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.main.id
  }
}

# Separate aws_route resource on the private table, the other common style.
resource "aws_route_table" "private" {
  vpc_id = local.vpc_id
}

resource "aws_route" "private_nat" {
  route_table_id         = aws_route_table.private.id
  destination_cidr_block = "0.0.0.0/0"
  nat_gateway_id         = aws_nat_gateway.main.id
}

resource "aws_route_table_association" "public" {
  count          = 2
  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = aws_route_table.public.id
}

resource "aws_route_table_association" "private" {
  count          = 2
  subnet_id      = aws_subnet.private[count.index].id
  route_table_id = aws_route_table.private.id
}

# A database tier with its own route table, chosen with coalescelist as terraform-aws-vpc does,
# and an internet route on it: these subnets are public.
resource "aws_subnet" "database" {
  count             = 2
  vpc_id            = local.vpc_id
  cidr_block        = cidrsubnet(var.cidr, 8, 30 + count.index)
  availability_zone = local.zones[count.index]
  tags              = { Name = "${var.name}-database-${count.index}" }
}

resource "aws_route_table" "database" {
  vpc_id = local.vpc_id
}

resource "aws_route" "database_internet" {
  route_table_id         = aws_route_table.database.id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = aws_internet_gateway.main.id
}

resource "aws_route_table_association" "database" {
  count          = 2
  subnet_id      = element(aws_subnet.database[*].id, count.index)
  route_table_id = element(coalescelist(aws_route_table.database[*].id, aws_route_table.private[*].id), 0)
}

# The VPC's defaults, adopted: none of them sits in a subnet or is used by the VPC.
resource "aws_default_route_table" "default" {
  default_route_table_id = aws_vpc.main.default_route_table_id
}

resource "aws_default_network_acl" "default" {
  default_network_acl_id = aws_vpc.main.default_network_acl_id
  # Every subnet not associated with another network ACL is associated with the default one,
  # so list them all: leaving one out makes every plan show drift and try to remove it.
  subnet_ids = concat(aws_subnet.public[*].id, aws_subnet.private[*].id, aws_subnet.database[*].id)
}

resource "aws_default_security_group" "default" {
  vpc_id = local.vpc_id
}

resource "aws_vpc_endpoint" "dynamodb" {
  vpc_id            = local.vpc_id
  service_name      = "com.amazonaws.us-east-1.dynamodb"
  vpc_endpoint_type = "Gateway"
  route_table_ids   = [aws_route_table.private.id]
}

resource "aws_security_group" "lambda" {
  name   = "${var.name}-lambda"
  vpc_id = local.vpc_id
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

output "vpc_id" {
  value = aws_vpc.main.id
}

output "public_subnet_ids" {
  value = aws_subnet.public[*].id
}

output "private_subnet_ids" {
  value = aws_subnet.private[*].id
}

output "lambda_security_group_id" {
  value = aws_security_group.lambda.id
}
