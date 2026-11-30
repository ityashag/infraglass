package inventory

import "testing"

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
