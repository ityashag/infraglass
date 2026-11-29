package inventory

import (
	"strings"
	"testing"
)

func riskOf(s *Snapshot, kind, addr string) *Risk {
	for i := range s.Risks {
		if s.Risks[i].Kind == kind && s.Risks[i].Address == addr {
			return &s.Risks[i]
		}
	}
	return nil
}

func TestBlastRadiusCountsDirectAndTransitiveDependents(t *testing.T) {
	snap := loadFixture(t, "state.json", Options{})
	direct, all := snap.Dependents("terraform_data.role")
	// The policy and both functions use the role directly.
	if len(direct) != 3 || len(all) != 3 {
		t.Errorf("role dependents: direct %v, all %v", direct, all)
	}
	r := byAddress(snap)["terraform_data.role"]
	if r.Dependents != 3 || r.DirectDependents != 3 {
		t.Errorf("role counts = %d/%d", r.DirectDependents, r.Dependents)
	}
	if d, a := snap.Dependents("terraform_data.function[0]"); len(d) != 0 || len(a) != 0 {
		t.Errorf("a leaf has dependents: %v %v", d, a)
	}
}

func TestPlanRisksForReplacesWithDependents(t *testing.T) {
	snap := loadFixture(t, "plan_change.json", Options{})
	if r := riskOf(snap, RiskDependents, "terraform_data.network"); r != nil {
		t.Errorf("an update isn't a replace: %+v", r)
	}
	if len(snap.Risks) == 0 && snap.Summary.Risks == nil {
		t.Fatalf("no risk summary")
	}
}

func TestStatefulReplaceAndDeleteAreHighRisks(t *testing.T) {
	plan := `{"format_version":"1.2","resource_changes":[
	 {"address":"aws_db_instance.main","mode":"managed","type":"aws_db_instance","name":"main","change":{"actions":["delete","create"],"before":{"id":"db-1"},"after":{},"after_unknown":{"id":true},"replace_paths":[["engine_version"]]}},
	 {"address":"aws_s3_bucket.logs","mode":"managed","type":"aws_s3_bucket","name":"logs","change":{"actions":["delete"],"before":{"id":"logs-bucket-1"},"after":null}},
	 {"address":"aws_instance.web","mode":"managed","type":"aws_instance","name":"web","change":{"actions":["delete","create"],"before":{"id":"i-1"},"after":{},"after_unknown":{"id":true}}}]}`
	snap, err := Load([]byte(plan), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if r := riskOf(snap, RiskStatefulReplace, "aws_db_instance.main"); r == nil || r.Severity != "high" {
		t.Errorf("replacing a database isn't a high risk: %+v", snap.Risks)
	}
	if r := riskOf(snap, RiskStatefulDelete, "aws_s3_bucket.logs"); r == nil || r.Severity != "high" {
		t.Errorf("deleting a bucket isn't a high risk: %+v", snap.Risks)
	}
	if riskOf(snap, RiskStatefulReplace, "aws_instance.web") != nil {
		t.Errorf("an instance isn't stateful storage")
	}
	if snap.Risks[0].Severity != "high" {
		t.Errorf("risks aren't sorted by severity: %+v", snap.Risks)
	}
}

func TestDriftIsReadFromThePlan(t *testing.T) {
	snap := loadFixture(t, "plan_drift.json", Options{})
	if len(snap.Drift) != 1 || snap.Drift[0].Address != "terraform_data.role" || snap.Summary.Drifted != 1 {
		t.Fatalf("drift = %+v", snap.Drift)
	}
	c := snap.Drift[0].Changes
	if len(c) == 0 || !strings.Contains(c[0].Path, "arn") {
		t.Errorf("drift changes = %+v", c)
	}
	if s, ok := c[0].Before.(string); !ok || strings.Contains(s, "123456789012") {
		t.Errorf("drift values aren't masked: %v", c[0].Before)
	}
	if !byAddress(snap)["terraform_data.role"].Drifted || riskOf(snap, RiskDrift, "terraform_data.role") == nil {
		t.Errorf("the drifted resource isn't marked")
	}
}

func TestChecksAreReadAndFailuresBecomeRisks(t *testing.T) {
	snap := loadFixture(t, "plan_checks.json", Options{})
	if snap.Summary.Checks["fail"] != 1 || snap.Summary.Checks["pass"] != 2 {
		t.Fatalf("check summary = %+v", snap.Summary.Checks)
	}
	var failed *Check
	for i := range snap.Checks {
		if snap.Checks[i].Status == "fail" {
			failed = &snap.Checks[i]
		}
	}
	if failed == nil || failed.Address != "check.health" || len(failed.Problems) != 1 || !strings.Contains(failed.Problems[0], "4 replicas") {
		t.Fatalf("failed check = %+v", failed)
	}
	r := riskOf(snap, RiskFailedCheck, "check.health")
	if r == nil || r.Severity != "high" || r.Message != "Check block failed: "+failed.Problems[0] {
		t.Errorf("a failed check isn't a high risk on its own address: %+v", snap.Risks)
	}
}

func TestCheckRisksNameTheirSubjectWithoutRepeatingTheAddress(t *testing.T) {
	plan := `{"format_version":"1.2","resource_changes":[],"checks":[
	 {"address":{"to_display":"terraform_data.web","kind":"resource"},"status":"fail","instances":[{"address":{"to_display":"terraform_data.web"},"status":"fail","problems":[{"message":"Needs two zones."}]}]},
	 {"address":{"to_display":"output.url","kind":"output_value"},"status":"error"},
	 {"address":{"to_display":"var.replicas","kind":"var"},"status":"fail"},
	 {"address":{"to_display":"check.health","kind":"check"},"status":"unknown"}]}`
	snap, err := Load([]byte(plan), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ severity, message string }{
		"terraform_data.web": {"high", "A condition on this resource failed: Needs two zones."},
		"output.url":         {"high", "A condition on this output couldn't be evaluated"},
		"var.replicas":       {"high", "Variable validation failed"},
		"check.health":       {"low", "Check block can only be evaluated during apply"},
	}
	for addr, w := range want {
		r := riskOf(snap, RiskFailedCheck, addr)
		if r == nil {
			t.Errorf("no risk for %s: %+v", addr, snap.Risks)
			continue
		}
		if r.Severity != w.severity || r.Message != w.message {
			t.Errorf("%s: got %s %q, want %s %q", addr, r.Severity, r.Message, w.severity, w.message)
		}
	}
}

func TestCheckProblemsAreScrubbed(t *testing.T) {
	plan := `{"format_version":"1.2","resource_changes":[],"checks":[{"address":{"to_display":"check.x","kind":"check"},"status":"fail",
	 "instances":[{"address":{"to_display":"check.x"},"status":"fail","problems":[{"message":"token=SYNTHETIC123456 leaked"}]}]}]}`
	snap, err := Load([]byte(plan), Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.Checks[0].Problems[0], "SYNTHETIC123456") {
		t.Errorf("problem message not scrubbed: %q", snap.Checks[0].Problems[0])
	}
}
