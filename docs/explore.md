# Explorers

The **Explore** view (key `e`) answers questions about the infrastructure itself. It has three tabs:
Network, Identity and access, and DynamoDB. Everything comes from the state or plan; nothing calls
a cloud API. The same data is in every snapshot (`insights`) and in exported reports.

![The network explorer: a VPC with public and private subnets, the reason for each, what runs in each, route tables and security groups](screenshot-explore.png)

## Network

For each VPC:

- **Subnets**, marked *public* or *private* with the reason ("its route table sends 0.0.0.0/0 to
  an internet gateway", or "through a NAT gateway"), and what is placed in each one. Placement
  comes from any attribute naming a subnet (instances, load balancers, Lambda `vpc_config`, ECS
  network configuration) and from DB and cache subnet groups.
- **Route tables** with every route and its target (internet, NAT, transit, peering, endpoint),
  including the main route table when a subnet has no association.
- **Gateways:** internet, egress-only, NAT and VPC endpoints.

**Security groups** list inbound rules (from inline blocks, `aws_security_group_rule`, and the
newer `aws_vpc_security_group_*_rule` resources), the resources that use each group, and
exposure findings:

| Severity | Finding |
|---|---|
| high | open to the internet (`0.0.0.0/0` or `::/0`) on every port |
| high | an administrative or data port open to the internet: SSH, RDP, MySQL, PostgreSQL, SQL Server, Oracle, MongoDB, Redis, Memcached, Elasticsearch, Redshift, Docker, etcd, Kibana, Kafka |
| medium | any other port open to the internet (except 80 and 443) |

## Identity and access

**Roles.** For each role:

- **Can be assumed by:** the principals in its trust policy (services, accounts, federated
  identities), linked to resources in the state where possible.
- **Policies:** inline policies (evaluated) and attachments. An attachment is *evaluated* when its
  policy document is in the same state; AWS-managed policies and policies outside the state are
  listed as *not evaluated*. Broad AWS-managed policies (AdministratorAccess, PowerUserAccess,
  IAMFullAccess and similar) are flagged.
- **Runs as this role:** Lambda functions, instances through their instance profile, tasks and
  anything else naming the role.
- **Can access:** resources its evaluated policies name, with the actions and which policy grants
  them.

**Resource policies.** Every resource that carries a resource-based policy (buckets, keys, log
resource policies and so on), who it lets in, and whether it is public.

**Observed, not effective.** Everything here is read from policy text. SCPs, session policies,
permission boundaries, conditions and Deny statements aren't evaluated, and the view says so on
every page and per policy.

## DynamoDB

For each table:

- **Keys:** partition and sort key, with types.
- **Indexes:** global and local secondary indexes, with their keys and projections.
- **Settings:** billing mode, capacity, encryption (and the KMS key), point-in-time recovery,
  deletion protection, TTL attribute, stream view type, replicas.
- **Who can read and who can write:** the exact `dynamodb:` actions per role, and whether they
  cover the table, its indexes or its stream.
- **Stream consumers:** event source mappings and the functions they invoke.
- **Referenced by:** resources whose attributes point at the table (environment variables, event
  source mappings, autoscaling targets).
- **Findings:** point-in-time recovery off (medium), deletion protection off (low).

## How far to trust it

The explorers read the attributes the AWS provider writes to state and plans. The
[accuracy tests](accuracy.md) check them against facts written by hand, on output recorded from
the real AWS provider. That's one stack: an unusual configuration may still be misread, so treat
findings as leads to check, and
[report anything wrong or missed](https://github.com/ityashag/infraglass/issues/new?template=wrong_result.yml).

In a plan, IDs of resources that don't exist yet are unknown. The explorers then follow the
configuration's references instead (a subnet association's `aws_subnet.public[count.index]`, a
module output such as `module.network.private_subnet_ids`), so subnets, placement and rules still
show before the first apply.

Infraglass never reads table contents. A read-only, opt-in sample viewer is designed in the
[roadmap](roadmap.md#research-a-dynamodb-data-viewer), but not built yet.
