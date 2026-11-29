#!/usr/bin/env python3
"""Writes internal/demo/aws_state.json: the sample AWS stack `infraglass demo` and the hosted demo
show. It is `terraform show -json` shaped, and every ID in it is made up; 123456789012 is AWS's
documented example account. Run from the repository root: python3 scripts/gen-demo-state.py
"""
import json

A, R, P = "123456789012", "us-east-1", "registry.terraform.io/hashicorp/aws"


def res(addr, typ, name, values, deps=None, sens=None, mode="managed", index=None):
    r = {"address": addr, "mode": mode, "type": typ, "name": name, "provider_name": P,
         "schema_version": 0, "values": values, "sensitive_values": sens or {}}
    if index is not None:
        r["index"] = index
    if deps:
        r["depends_on"] = deps
    return r


def pol(statements):
    return json.dumps({"Version": "2012-10-17", "Statement": statements}, separators=(",", ":"))


def arn(service, rest, region=R):
    return f"arn:aws:{service}:{region}:{A}:{rest}"


kms_id = "4f1c2a9e-7d3b-4e8a-9c61-2b5d8e0f3a17"
kms_arn = arn("kms", f"key/{kms_id}")
table_arn = arn("dynamodb", "table/demo-items")
stream_arn = table_arn + "/stream/2026-01-02T03:04:05.000"
role_arn = f"arn:aws:iam::{A}:role/demo-api-role"
ci_arn = f"arn:aws:iam::{A}:role/demo-ci-deploy"
bastion_role_arn = f"arn:aws:iam::{A}:role/demo-bastion-role"
lg_arn = arn("logs", "log-group:/aws/lambda/demo-api")
fn_arn = arn("lambda", "function:demo-api")
worker_arn = arn("lambda", "function:demo-stream-worker")
bucket_arn = "arn:aws:s3:::demo-assets-7f3a"
api_id = "a1b2c3d4e5"
vpc_id = "vpc-0a1b2c3d4e5f60718"
pub = ["subnet-0aa11bb22cc33dd44", "subnet-0ee55ff66aa77bb88"]
prv = ["subnet-0c1c2c3c4c5c6c7c8", "subnet-0d1d2d3d4d5d6d7d8"]
sg_lambda, sg_alb, sg_bastion, sg_db = "sg-0c1d2e3f4a5b6c7d8", "sg-0a1a2a3a4a5a6a7a8", "sg-0b1b2b3b4b5b6b7b8", "sg-0d1e2f3a4b5c6d7e8"
igw, nat, eip = "igw-0f1e2d3c4b5a69788", "nat-0a9b8c7d6e5f40312", "eipalloc-0123456789abcdef0"
rt_pub, rt_prv = "rtb-0a1b2c3d4e5f60001", "rtb-0a1b2c3d4e5f60002"

net = [
    res("module.network.aws_vpc.main", "aws_vpc", "main", {"arn": arn("ec2", f"vpc/{vpc_id}"), "id": vpc_id, "cidr_block": "10.20.0.0/16", "enable_dns_hostnames": True, "enable_dns_support": True, "tags": {"Name": "demo"}}),
    res("module.network.aws_internet_gateway.main", "aws_internet_gateway", "main", {"arn": arn("ec2", f"internet-gateway/{igw}"), "id": igw, "vpc_id": vpc_id, "tags": {"Name": "demo"}}, deps=["module.network.aws_vpc.main"]),
    res("module.network.aws_eip.nat", "aws_eip", "nat", {"id": eip, "allocation_id": eip, "domain": "vpc", "public_ip": "198.51.100.24"}),
]
for i, (sid, cidr, az) in enumerate([(pub[0], "10.20.101.0/24", "us-east-1a"), (pub[1], "10.20.102.0/24", "us-east-1b")]):
    net.append(res(f"module.network.aws_subnet.public[{i}]", "aws_subnet", "public", {"arn": arn("ec2", f"subnet/{sid}"), "id": sid, "vpc_id": vpc_id, "cidr_block": cidr, "availability_zone": az, "map_public_ip_on_launch": True, "tags": {"Name": f"demo-public-{az[-1]}"}}, deps=["module.network.aws_vpc.main"], index=i))
for i, (sid, cidr, az) in enumerate([(prv[0], "10.20.1.0/24", "us-east-1a"), (prv[1], "10.20.2.0/24", "us-east-1b")]):
    net.append(res(f"module.network.aws_subnet.private[{i}]", "aws_subnet", "private", {"arn": arn("ec2", f"subnet/{sid}"), "id": sid, "vpc_id": vpc_id, "cidr_block": cidr, "availability_zone": az, "map_public_ip_on_launch": False, "tags": {"Name": f"demo-private-{az[-1]}"}}, deps=["module.network.aws_vpc.main"], index=i))
net += [
    res("module.network.aws_nat_gateway.main", "aws_nat_gateway", "main", {"id": nat, "allocation_id": eip, "subnet_id": pub[0], "connectivity_type": "public", "tags": {"Name": "demo"}}, deps=["module.network.aws_eip.nat", "module.network.aws_subnet.public"]),
    res("module.network.aws_route_table.public", "aws_route_table", "public", {"arn": arn("ec2", f"route-table/{rt_pub}"), "id": rt_pub, "vpc_id": vpc_id, "route": [{"cidr_block": "0.0.0.0/0", "gateway_id": igw}], "tags": {"Name": "demo-public"}}, deps=["module.network.aws_internet_gateway.main"]),
    res("module.network.aws_route_table.private", "aws_route_table", "private", {"arn": arn("ec2", f"route-table/{rt_prv}"), "id": rt_prv, "vpc_id": vpc_id, "route": [{"cidr_block": "0.0.0.0/0", "nat_gateway_id": nat}], "tags": {"Name": "demo-private"}}, deps=["module.network.aws_nat_gateway.main"]),
]
for i in range(2):
    net.append(res(f"module.network.aws_route_table_association.public[{i}]", "aws_route_table_association", "public", {"id": f"rtbassoc-0p{i}", "route_table_id": rt_pub, "subnet_id": pub[i]}, deps=["module.network.aws_route_table.public", "module.network.aws_subnet.public"], index=i))
    net.append(res(f"module.network.aws_route_table_association.private[{i}]", "aws_route_table_association", "private", {"id": f"rtbassoc-0r{i}", "route_table_id": rt_prv, "subnet_id": prv[i]}, deps=["module.network.aws_route_table.private", "module.network.aws_subnet.private"], index=i))
net.append(res("module.network.aws_security_group.lambda", "aws_security_group", "lambda", {"arn": arn("ec2", f"security-group/{sg_lambda}"), "id": sg_lambda, "name": "demo-lambda", "vpc_id": vpc_id, "ingress": [],
    "egress": [{"cidr_blocks": ["0.0.0.0/0"], "from_port": 443, "to_port": 443, "protocol": "tcp", "description": "HTTPS out", "ipv6_cidr_blocks": [], "security_groups": [], "self": False}]}, deps=["module.network.aws_vpc.main"]))

sgrule = lambda port, cidr, desc: {"cidr_blocks": [cidr], "from_port": port, "to_port": port, "protocol": "tcp", "description": desc, "ipv6_cidr_blocks": [], "security_groups": [], "self": False}
root = [
    res("data.aws_caller_identity.current", "aws_caller_identity", "current", {"account_id": A, "arn": f"arn:aws:sts::{A}:assumed-role/demo-admin/session", "id": A, "user_id": "AROAEXAMPLEID:session"}, mode="data"),
    res("aws_kms_key.data", "aws_kms_key", "data", {"arn": kms_arn, "id": kms_id, "key_id": kms_id, "description": "Encrypts the demo table, database and logs", "enable_key_rotation": True, "deletion_window_in_days": 30,
        "policy": pol([{"Sid": "Root", "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{A}:root"}, "Action": "kms:*", "Resource": "*"},
                       {"Sid": "Api", "Effect": "Allow", "Principal": {"AWS": role_arn}, "Action": ["kms:Decrypt", "kms:GenerateDataKey"], "Resource": "*"}])}, deps=["aws_iam_role.api"]),
    res("aws_kms_alias.data", "aws_kms_alias", "data", {"arn": arn("kms", "alias/demo-data"), "id": "alias/demo-data", "name": "alias/demo-data", "target_key_arn": kms_arn, "target_key_id": kms_id}, deps=["aws_kms_key.data"]),
    res("aws_dynamodb_table.items", "aws_dynamodb_table", "items", {"arn": table_arn, "id": "demo-items", "name": "demo-items", "billing_mode": "PAY_PER_REQUEST", "hash_key": "pk", "range_key": "sk", "table_class": "STANDARD",
        "attribute": [{"name": "pk", "type": "S"}, {"name": "sk", "type": "S"}, {"name": "status", "type": "S"}, {"name": "created_at", "type": "N"}],
        "global_secondary_index": [{"name": "by_status", "hash_key": "status", "range_key": "created_at", "projection_type": "INCLUDE", "non_key_attributes": ["title"]}],
        "local_secondary_index": [{"name": "by_created", "range_key": "created_at", "projection_type": "KEYS_ONLY", "non_key_attributes": []}],
        "stream_enabled": True, "stream_view_type": "NEW_AND_OLD_IMAGES", "stream_arn": stream_arn, "ttl": [{"enabled": True, "attribute_name": "expires_at"}],
        "deletion_protection_enabled": True, "point_in_time_recovery": [{"enabled": True}], "server_side_encryption": [{"enabled": True, "kms_key_arn": kms_arn}], "tags": {"app": "demo"}}, deps=["aws_kms_key.data"]),
    res("aws_iam_role.api", "aws_iam_role", "api", {"arn": role_arn, "id": "demo-api-role", "name": "demo-api-role", "path": "/", "max_session_duration": 3600,
        "assume_role_policy": pol([{"Effect": "Allow", "Principal": {"Service": "lambda.amazonaws.com"}, "Action": "sts:AssumeRole"}])}),
    res("aws_iam_role_policy.api", "aws_iam_role_policy", "api", {"id": "demo-api-role:demo-api-access", "name": "demo-api-access", "role": "demo-api-role",
        "policy": pol([{"Sid": "Items", "Effect": "Allow", "Action": ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:Query"], "Resource": [table_arn, table_arn + "/index/*"]},
                       {"Sid": "Stream", "Effect": "Allow", "Action": ["dynamodb:GetRecords", "dynamodb:GetShardIterator", "dynamodb:DescribeStream"], "Resource": stream_arn},
                       {"Sid": "Decrypt", "Effect": "Allow", "Action": ["kms:Decrypt", "kms:GenerateDataKey"], "Resource": kms_arn},
                       {"Sid": "Logs", "Effect": "Allow", "Action": ["logs:CreateLogStream", "logs:PutLogEvents"], "Resource": lg_arn + ":*"},
                       {"Sid": "Assets", "Effect": "Allow", "Action": "s3:*", "Resource": [bucket_arn, bucket_arn + "/*"]},
                       {"Sid": "Network", "Effect": "Allow", "Action": ["ec2:CreateNetworkInterface", "ec2:DescribeNetworkInterfaces", "ec2:DeleteNetworkInterface"], "Resource": "*"}])},
        deps=["aws_iam_role.api", "aws_dynamodb_table.items", "aws_kms_key.data", "aws_cloudwatch_log_group.api", "aws_s3_bucket.assets"]),
    res("aws_iam_role_policy_attachment.api_basic", "aws_iam_role_policy_attachment", "api_basic", {"id": "demo-api-role-basic", "role": "demo-api-role", "policy_arn": "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"}, deps=["aws_iam_role.api"]),
    res("aws_cloudwatch_log_group.api", "aws_cloudwatch_log_group", "api", {"arn": lg_arn, "id": "/aws/lambda/demo-api", "name": "/aws/lambda/demo-api", "retention_in_days": 30, "kms_key_id": kms_arn}, deps=["aws_kms_key.data"]),
    res("aws_lambda_function.api", "aws_lambda_function", "api", {"arn": fn_arn, "id": "demo-api", "function_name": "demo-api", "role": role_arn, "runtime": "python3.13", "handler": "app.handler", "architectures": ["arm64"], "memory_size": 512, "timeout": 30, "kms_key_arn": kms_arn,
        "environment": [{"variables": {"TABLE_NAME": "demo-items", "API_TOKEN": "demo-value-not-a-secret"}}],
        "logging_config": [{"log_format": "JSON", "log_group": "/aws/lambda/demo-api"}],
        "vpc_config": [{"subnet_ids": prv, "security_group_ids": [sg_lambda], "vpc_id": vpc_id}]},
        sens={"environment": [{"variables": {"API_TOKEN": True}}]},
        deps=["aws_iam_role.api", "aws_iam_role_policy.api", "aws_cloudwatch_log_group.api", "aws_kms_key.data", "module.network.aws_subnet.private", "module.network.aws_security_group.lambda"]),
    res("aws_lambda_function.stream_worker", "aws_lambda_function", "stream_worker", {"arn": worker_arn, "id": "demo-stream-worker", "function_name": "demo-stream-worker", "role": role_arn, "runtime": "python3.13", "handler": "worker.handler", "architectures": ["arm64"], "memory_size": 256, "timeout": 60,
        "environment": [{"variables": {"TABLE_NAME": "demo-items"}}]}, deps=["aws_iam_role.api"]),
    res("aws_lambda_event_source_mapping.items_stream", "aws_lambda_event_source_mapping", "items_stream", {"id": "1c2d3e4f-0000-4a5b-8c9d-0e1f2a3b4c5d", "uuid": "1c2d3e4f-0000-4a5b-8c9d-0e1f2a3b4c5d", "event_source_arn": stream_arn, "function_name": worker_arn, "starting_position": "LATEST", "batch_size": 100}, deps=["aws_dynamodb_table.items", "aws_lambda_function.stream_worker"]),
    res("aws_apigatewayv2_api.http", "aws_apigatewayv2_api", "http", {"arn": f"arn:aws:apigateway:{R}::/apis/{api_id}", "id": api_id, "name": "demo-api", "protocol_type": "HTTP", "api_endpoint": f"https://{api_id}.execute-api.{R}.amazonaws.com", "execution_arn": arn("execute-api", api_id)}),
    res("aws_apigatewayv2_integration.lambda", "aws_apigatewayv2_integration", "lambda", {"id": "int0a1b2c3", "api_id": api_id, "integration_type": "AWS_PROXY", "integration_uri": fn_arn}, deps=["aws_apigatewayv2_api.http", "aws_lambda_function.api"]),
    res("aws_lambda_permission.api", "aws_lambda_permission", "api", {"id": "AllowAPIGatewayInvoke", "action": "lambda:InvokeFunction", "function_name": fn_arn, "principal": "apigateway.amazonaws.com", "source_arn": arn("execute-api", f"{api_id}/*/*")}, deps=["aws_lambda_function.api", "aws_apigatewayv2_api.http"]),
    res("aws_s3_bucket.assets", "aws_s3_bucket", "assets", {"arn": bucket_arn, "id": "demo-assets-7f3a", "bucket": "demo-assets-7f3a"}),
    res("aws_s3_bucket_policy.assets", "aws_s3_bucket_policy", "assets", {"id": "demo-assets-7f3a", "bucket": "demo-assets-7f3a",
        "policy": pol([{"Sid": "PublicRead", "Effect": "Allow", "Principal": "*", "Action": "s3:GetObject", "Resource": bucket_arn + "/*"},
                       {"Sid": "ApiWrite", "Effect": "Allow", "Principal": {"AWS": role_arn}, "Action": ["s3:PutObject"], "Resource": bucket_arn + "/*"}])}, deps=["aws_s3_bucket.assets", "aws_iam_role.api"]),
    res("aws_iam_role.ci", "aws_iam_role", "ci", {"arn": ci_arn, "id": "demo-ci-deploy", "name": "demo-ci-deploy", "path": "/",
        "assume_role_policy": pol([{"Effect": "Allow", "Principal": {"Federated": f"arn:aws:iam::{A}:oidc-provider/token.actions.githubusercontent.com"}, "Action": "sts:AssumeRoleWithWebIdentity",
                                    "Condition": {"StringLike": {"token.actions.githubusercontent.com:sub": "repo:example/demo:ref:refs/heads/main"}}}])}),
    res("aws_iam_role_policy_attachment.ci_admin", "aws_iam_role_policy_attachment", "ci_admin", {"id": "demo-ci-deploy-admin", "role": "demo-ci-deploy", "policy_arn": "arn:aws:iam::aws:policy/AdministratorAccess"}, deps=["aws_iam_role.ci"]),
    res("aws_security_group.alb", "aws_security_group", "alb", {"arn": arn("ec2", f"security-group/{sg_alb}"), "id": sg_alb, "name": "demo-alb", "vpc_id": vpc_id,
        "ingress": [sgrule(443, "0.0.0.0/0", "HTTPS from anywhere"), sgrule(80, "0.0.0.0/0", "HTTP redirect")], "egress": [{"cidr_blocks": ["0.0.0.0/0"], "from_port": 0, "to_port": 0, "protocol": "-1", "ipv6_cidr_blocks": [], "security_groups": [], "self": False}]}, deps=["module.network.aws_vpc.main"]),
    res("aws_security_group.bastion", "aws_security_group", "bastion", {"arn": arn("ec2", f"security-group/{sg_bastion}"), "id": sg_bastion, "name": "demo-bastion", "vpc_id": vpc_id,
        "ingress": [sgrule(22, "0.0.0.0/0", "SSH (temporary)")], "egress": [{"cidr_blocks": ["0.0.0.0/0"], "from_port": 0, "to_port": 0, "protocol": "-1", "ipv6_cidr_blocks": [], "security_groups": [], "self": False}]}, deps=["module.network.aws_vpc.main"]),
    res("aws_security_group.db", "aws_security_group", "db", {"arn": arn("ec2", f"security-group/{sg_db}"), "id": sg_db, "name": "demo-db", "vpc_id": vpc_id, "ingress": [], "egress": []}, deps=["module.network.aws_vpc.main"]),
    res("aws_security_group_rule.db_from_lambda", "aws_security_group_rule", "db_from_lambda", {"id": "sgrule-1234567890", "type": "ingress", "security_group_id": sg_db, "from_port": 5432, "to_port": 5432, "protocol": "tcp", "source_security_group_id": sg_lambda, "description": "PostgreSQL from the API"}, deps=["aws_security_group.db", "module.network.aws_security_group.lambda"]),
    res("aws_lb.api", "aws_lb", "api", {"arn": arn("elasticloadbalancing", "loadbalancer/app/demo-api/50dc6c495c0c9188"), "id": arn("elasticloadbalancing", "loadbalancer/app/demo-api/50dc6c495c0c9188"), "name": "demo-api", "load_balancer_type": "application", "internal": False, "subnets": pub, "security_groups": [sg_alb], "dns_name": "demo-api-123456.us-east-1.elb.amazonaws.com"}, deps=["module.network.aws_subnet.public", "aws_security_group.alb"]),
    res("aws_iam_role.bastion", "aws_iam_role", "bastion", {"arn": bastion_role_arn, "id": "demo-bastion-role", "name": "demo-bastion-role", "path": "/",
        "assume_role_policy": pol([{"Effect": "Allow", "Principal": {"Service": "ec2.amazonaws.com"}, "Action": "sts:AssumeRole"}])}),
    res("aws_iam_role_policy_attachment.bastion_ssm", "aws_iam_role_policy_attachment", "bastion_ssm", {"id": "demo-bastion-ssm", "role": "demo-bastion-role", "policy_arn": "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"}, deps=["aws_iam_role.bastion"]),
    res("aws_iam_instance_profile.bastion", "aws_iam_instance_profile", "bastion", {"arn": f"arn:aws:iam::{A}:instance-profile/demo-bastion", "id": "demo-bastion", "name": "demo-bastion", "role": "demo-bastion-role"}, deps=["aws_iam_role.bastion"]),
    res("aws_instance.bastion", "aws_instance", "bastion", {"arn": arn("ec2", "instance/i-0abc123def4567890"), "id": "i-0abc123def4567890", "ami": "ami-0123456789abcdef0", "instance_type": "t4g.micro", "subnet_id": pub[0], "vpc_security_group_ids": [sg_bastion], "iam_instance_profile": "demo-bastion", "associate_public_ip_address": True, "public_ip": "203.0.113.10"},
        deps=["module.network.aws_subnet.public", "aws_security_group.bastion", "aws_iam_instance_profile.bastion"]),
    res("aws_db_subnet_group.main", "aws_db_subnet_group", "main", {"arn": arn("rds", "subgrp:demo-db"), "id": "demo-db", "name": "demo-db", "subnet_ids": prv}, deps=["module.network.aws_subnet.private"]),
    res("aws_db_instance.main", "aws_db_instance", "main", {"arn": arn("rds", "db:demo-db"), "id": "db-ABCDEFGHIJKLMNOP", "identifier": "demo-db", "engine": "postgres", "engine_version": "17.2", "instance_class": "db.t4g.micro", "allocated_storage": 20,
        "db_subnet_group_name": "demo-db", "vpc_security_group_ids": [sg_db], "storage_encrypted": True, "kms_key_id": kms_arn, "publicly_accessible": False, "multi_az": False, "backup_retention_period": 7, "deletion_protection": True,
        "username": "app", "password": "demo-value-not-a-secret"}, sens={"password": True}, deps=["aws_db_subnet_group.main", "aws_security_group.db", "aws_kms_key.data"]),
]
state = {"format_version": "1.0", "terraform_version": "1.17.2", "values": {
    "outputs": {"api_endpoint": {"sensitive": False, "value": f"https://{api_id}.execute-api.{R}.amazonaws.com", "type": "string"}},
    "root_module": {"resources": root, "child_modules": [{"address": "module.network", "resources": net}]}}}
with open("internal/demo/aws_state.json", "w") as f:
    json.dump(state, f, indent=1)
    f.write("\n")
print(len(root) + len(net), "resources")
