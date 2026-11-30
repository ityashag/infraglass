package inventory

import (
	"strings"
	"testing"
)

func TestDriftCountsOnlyChangesToRecordedValues(t *testing.T) {
	before := map[string]any{
		"tags": nil, "managed_policy_arns": []any{}, "attachment_count": int64(0), "policy": "",
		"ingress": []any{map[string]any{"from_port": int64(22)}}, "name": "shop", "enabled": true,
	}
	after := map[string]any{
		"tags": map[string]any{}, "managed_policy_arns": []any{"arn:aws:iam::aws:policy/X"}, "attachment_count": int64(1),
		"policy": `{"Statement":[]}`, "ingress": []any{map[string]any{"from_port": int64(22)}, map[string]any{"from_port": int64(3389)}},
		"name": "shop", "enabled": false,
	}
	b, a := meaningfulDrift(before, after)
	if len(b) != 2 || b["ingress"] == nil || b["enabled"] == nil || a["enabled"] != false {
		t.Errorf("kept %v, want only ingress and enabled", b)
	}
	if b, _ := meaningfulDrift(map[string]any{"tags": nil}, map[string]any{"tags": map[string]any{}}); b != nil {
		t.Errorf("tags going from null to {} counted as drift: %v", b)
	}
	if b, _ := meaningfulDrift(map[string]any{"name": "a"}, map[string]any{}); b == nil {
		t.Errorf("a recorded value that disappeared wasn't drift")
	}
}

func TestHasLongerKeepsOnlyTheMostSpecificReference(t *testing.T) {
	refs := []string{"module.network.private_subnet_ids", "module.network", "aws_subnet.public[0].id", "aws_subnet.public[0]", "aws_subnet.public"}
	for ref, want := range map[string]bool{
		"module.network": true, "module.network.private_subnet_ids": false,
		"aws_subnet.public": true, "aws_subnet.public[0]": true, "aws_subnet.public[0].id": false,
	} {
		if got := hasLonger(ref, refs); got != want {
			t.Errorf("hasLonger(%q) = %v, want %v", ref, got, want)
		}
	}
	if hasLonger("aws_subnet.pub", []string{"aws_subnet.public"}) {
		t.Errorf("a name that only starts the same was treated as longer")
	}
}

func TestEgressOnlyIPv6RouteIsDescribedAsOutboundOnly(t *testing.T) {
	vpc := &VPC{RouteTables: []*RouteTable{{Address: "aws_route_table.private", Routes: []Route{{Destination: "::/0", TargetKind: "egress-only"}}}}}
	public, reason := subnetExposure(&Subnet{RouteTable: "aws_route_table.private"}, vpc)
	if public || !strings.Contains(reason, "egress-only") || !strings.Contains(reason, "outbound IPv6 only") {
		t.Errorf("got public=%v, %q", public, reason)
	}
}

func TestPendingVariableValidationsAreNotRisks(t *testing.T) {
	plan := `{"format_version":"1.2","resource_changes":[],"checks":[
	 {"address":{"to_display":"var.rules","kind":"var"},"status":"unknown"},
	 {"address":{"to_display":"check.health","kind":"check"},"status":"unknown"}]}`
	snap, err := Load([]byte(plan), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Risks) != 1 || snap.Risks[0].Address != "check.health" {
		t.Errorf("risks = %+v, want only the pending check block", snap.Risks)
	}
	if len(snap.Checks) != 2 {
		t.Errorf("checks = %d, want both still listed", len(snap.Checks))
	}
}
