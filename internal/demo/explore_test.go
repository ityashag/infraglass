package demo

import (
	"strings"
	"testing"

	"github.com/ityashag/infraglass/internal/inventory"
)

func sample(t *testing.T) *inventory.Snapshot {
	t.Helper()
	// The explorers are checked on the sample state the demo's plan is built on: the plan
	// leaves some of its values unknown until apply, as a real one would.
	snap, err := inventory.Load(awsState, inventory.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestNetworkExplorer(t *testing.T) {
	n := sample(t).Insights.Network
	if n == nil || len(n.VPCs) != 1 {
		t.Fatalf("network = %+v", n)
	}
	vpc := n.VPCs[0]
	if vpc.CIDR != "10.20.0.0/16" || len(vpc.Subnets) != 4 || len(vpc.RouteTables) != 2 || len(vpc.Gateways) != 2 {
		t.Fatalf("vpc = %s, %d subnets, %d route tables, %d gateways", vpc.CIDR, len(vpc.Subnets), len(vpc.RouteTables), len(vpc.Gateways))
	}
	public, private := 0, 0
	for _, s := range vpc.Subnets {
		if s.Public {
			public++
			if !strings.Contains(s.Reason, "internet gateway") {
				t.Errorf("public subnet reason = %q", s.Reason)
			}
		} else {
			private++
			if !strings.Contains(s.Reason, "NAT") {
				t.Errorf("private subnet reason = %q", s.Reason)
			}
		}
	}
	if public != 2 || private != 2 {
		t.Errorf("public %d, private %d", public, private)
	}
	placed := map[string]bool{}
	for _, s := range vpc.Subnets {
		for _, r := range s.Resources {
			placed[r] = true
		}
	}
	for _, want := range []string{"aws_instance.bastion", "aws_lb.api", "aws_lambda_function.api", "aws_db_instance.main"} {
		if !placed[want] {
			t.Errorf("%s isn't placed in a subnet", want)
		}
	}
	sgs := map[string]*inventory.SecurityGroup{}
	for _, sg := range n.SecurityGroups {
		sgs[sg.Address] = sg
	}
	bastion := sgs["aws_security_group.bastion"]
	if bastion == nil || len(bastion.Findings) != 1 || !strings.Contains(bastion.Findings[0].Message, "SSH") || bastion.UsedBy[0] != "aws_instance.bastion" {
		t.Errorf("bastion sg = %+v", bastion)
	}
	if alb := sgs["aws_security_group.alb"]; alb == nil || len(alb.Findings) != 0 {
		t.Errorf("HTTPS and HTTP to a load balancer shouldn't be findings: %+v", alb)
	}
	db := sgs["aws_security_group.db"]
	if db == nil || len(db.Ingress) != 1 || db.Ingress[0].Sources[0] != "module.network.aws_security_group.lambda" || db.Ingress[0].Ports != "5432" {
		t.Errorf("db sg ingress = %+v", db)
	}
}

func TestIAMExplorer(t *testing.T) {
	iam := sample(t).Insights.IAM
	if iam == nil || len(iam.Roles) != 3 || len(iam.NotEvaluated) == 0 {
		t.Fatalf("iam = %+v", iam)
	}
	roles := map[string]*inventory.IAMRole{}
	for _, r := range iam.Roles {
		roles[r.Address] = r
	}
	api := roles["aws_iam_role.api"]
	if len(api.TrustedBy) != 1 || api.TrustedBy[0].Value != "lambda.amazonaws.com" {
		t.Errorf("api trust = %+v", api.TrustedBy)
	}
	if len(api.UsedBy) != 2 {
		t.Errorf("api used by = %v, want both functions", api.UsedBy)
	}
	reach := map[string]bool{}
	for _, a := range api.CanAccess {
		reach[a.Address] = true
	}
	for _, want := range []string{"aws_dynamodb_table.items", "aws_s3_bucket.assets", "aws_kms_key.data"} {
		if !reach[want] {
			t.Errorf("api can't reach %s: %+v", want, api.CanAccess)
		}
	}
	var basic *inventory.RolePolicy
	for i := range api.Policies {
		if strings.Contains(api.Policies[i].ARN, "AWSLambdaBasicExecutionRole") {
			basic = &api.Policies[i]
		}
	}
	if basic == nil || basic.Evaluated || !strings.Contains(basic.Note, "AWS-managed") || len(api.NotEvaluated) == 0 {
		t.Errorf("an AWS-managed attachment must be marked not evaluated: %+v / %v", basic, api.NotEvaluated)
	}
	ci := roles["aws_iam_role.ci"]
	if len(ci.Findings) == 0 || ci.Findings[0].Rule != "broad-managed-policy" {
		t.Errorf("AdministratorAccess on the CI role isn't flagged: %+v", ci.Findings)
	}
	bastion := roles["aws_iam_role.bastion"]
	if strings.Join(bastion.UsedBy, ",") != "aws_iam_instance_profile.bastion,aws_instance.bastion" {
		t.Errorf("bastion role used by = %v", bastion.UsedBy)
	}
	var public *inventory.ResourcePolicy
	for _, rp := range iam.ResourcePolicies {
		if rp.Public {
			public = rp
		}
	}
	if public == nil || public.Address != "aws_s3_bucket_policy.assets" || iam.ResourcePolicies[0] != public {
		t.Errorf("the public bucket policy should be listed first: %+v", iam.ResourcePolicies)
	}
}

func TestDynamoExplorer(t *testing.T) {
	tables := sample(t).Insights.DynamoDB
	if len(tables) != 1 {
		t.Fatalf("tables = %d", len(tables))
	}
	tb := tables[0]
	if tb.HashKey.Name != "pk" || tb.HashKey.Type != "S" || tb.RangeKey == nil || tb.RangeKey.Name != "sk" {
		t.Errorf("keys = %+v %+v", tb.HashKey, tb.RangeKey)
	}
	if len(tb.GSIs) != 1 || tb.GSIs[0].HashKey.Name != "status" || tb.GSIs[0].Projection != "INCLUDE" || len(tb.LSIs) != 1 {
		t.Errorf("indexes = %+v / %+v", tb.GSIs, tb.LSIs)
	}
	if tb.TTL != "expires_at" || !tb.PITR || tb.DeletionProtection || tb.Encryption != "AWS KMS" || len(tb.Findings) != 1 || tb.Findings[0].Rule != "no-deletion-protection" {
		t.Errorf("settings = ttl %q pitr %v dp %v enc %q findings %v", tb.TTL, tb.PITR, tb.DeletionProtection, tb.Encryption, tb.Findings)
	}
	if tb.Stream == nil || len(tb.Stream.Consumers) != 1 || !strings.Contains(tb.Stream.Consumers[0], "demo-stream-worker") {
		t.Errorf("stream = %+v", tb.Stream)
	}
	if len(tb.Readers) != 1 || tb.Readers[0].Address != "aws_iam_role.api" || len(tb.Writers) != 1 {
		t.Fatalf("readers %+v writers %+v", tb.Readers, tb.Writers)
	}
	if tb.Readers[0].Scope != "table, indexes, stream" {
		t.Errorf("reader scope = %q", tb.Readers[0].Scope)
	}
	if got := strings.Join(tb.Writers[0].Actions, ","); got != "dynamodb:PutItem,dynamodb:UpdateItem" {
		t.Errorf("writer actions = %s", got)
	}
	refs := strings.Join(tb.References, ",")
	if !strings.Contains(refs, "aws_lambda_function.api") || !strings.Contains(refs, "aws_lambda_event_source_mapping.items_stream") {
		t.Errorf("references = %s", refs)
	}
}
