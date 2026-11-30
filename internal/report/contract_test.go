package report

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ityashag/infraglass/internal/live"
)

func runFrom(t *testing.T, name string) *live.Run {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	run := live.NewRun(name, nil)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		run.Apply(sc.Bytes())
	}
	return run
}

func TestJSONContractForAPlanWithItsApply(t *testing.T) {
	p := payload(t, "plan_change.json")
	p.Runs = []*live.Run{runFrom(t, "apply_change.jsonl")}
	out := BuildJSON(p)
	if out.Schema != SchemaV1 || out.Source.Kind != "plan" || len(out.Changes) != 5 {
		t.Fatalf("header = %+v, %d changes", out.Source, len(out.Changes))
	}
	var replace *JSONChange
	for i := range out.Changes {
		if out.Changes[i].Address == "terraform_data.function[0]" {
			replace = &out.Changes[i]
		}
	}
	if replace == nil || replace.Action != "replace" || len(replace.ForcesReplacement) != 1 || replace.ForcesReplacement[0] != "triggers_replace[0]" {
		t.Errorf("replace = %+v", replace)
	}
	o := out.Runs[0].Outcome
	if o == nil || o.Planned != 5 || o.Applied != 5 || o.Failed != 0 || o.NotAttempted != 0 {
		t.Errorf("outcome = %+v", o)
	}
	data, _ := json.Marshal(out)
	for _, key := range []string{`"schema"`, `"changes"`, `"risks"`, `"findings"`, `"drift"`, `"checks"`, `"runs"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("contract lacks %s", key)
		}
	}
	if strings.Contains(string(data), "net-0a1b2c3d4e5f") {
		t.Errorf("the JSON contract carries attribute values; it should carry paths only")
	}
}

func TestCompareReportsFailuresAndUnattempted(t *testing.T) {
	plan := load(t, "plan_change.json")
	run := runFrom(t, "apply_errored.jsonl")
	o := Compare(plan, run)
	if o.Applied != 0 || o.NotAttempted != 5 || o.Unplanned != 1 || o.Planned != 5 {
		t.Errorf("outcome = %+v", o)
	}
	var unplanned *OutcomeItem
	for i := range o.Resources {
		if o.Resources[i].Result == ResultUnplanned {
			unplanned = &o.Resources[i]
		}
	}
	if unplanned == nil || unplanned.Address != "terraform_data.broken" {
		t.Errorf("unplanned = %+v", unplanned)
	}
}

func TestGates(t *testing.T) {
	if _, err := ParseGates("risk,nope"); err == nil {
		t.Error("an unknown gate was accepted")
	}
	gates, err := ParseGates(" delete , failed-check,,drift")
	if err != nil || len(gates) != 3 {
		t.Fatalf("gates = %v, %v", gates, err)
	}
	change := payload(t, "plan_change.json")
	if g := Evaluate(change, []string{"delete"}); g.Passed || len(g.Reasons) != 3 {
		t.Errorf("delete gate = %+v", g)
	}
	if g := Evaluate(change, []string{"drift", "failed-check", "stateful-change"}); !g.Passed || len(g.Failed) != 0 {
		t.Errorf("clean plan failed: %+v", g)
	}
	if g := Evaluate(change, []string{"drift", "delete", "failed-check"}); g.Passed || len(g.Failed) != 1 || g.Failed[0] != "delete" {
		t.Errorf("only the delete gate should be listed as failed: %+v", g.Failed)
	}
	if g := Evaluate(payload(t, "plan_checks.json"), []string{"failed-check"}); g.Passed {
		t.Errorf("failed check passed the gate")
	}
	if g := Evaluate(payload(t, "plan_drift.json"), []string{"drift"}); g.Passed || !strings.Contains(g.Reasons[0], "terraform_data.role") {
		t.Errorf("drift gate = %+v", g)
	}
	failed := payload(t, "state.json")
	failed.Runs = []*live.Run{runFrom(t, "apply_errored.jsonl")}
	if g := Evaluate(failed, []string{"failed-run"}); g.Passed {
		t.Errorf("a failed run passed")
	}
	if g := Evaluate(failed, nil); !g.Passed || g.FailOn == nil {
		t.Errorf("no gates must pass: %+v", g)
	}
}

func TestMarkdownShowsGatesRisksDriftChecksAndOutcome(t *testing.T) {
	p := payload(t, "plan_drift.json")
	p.Runs = []*live.Run{runFrom(t, "apply_change.jsonl")}
	g := Evaluate(p, []string{"drift"})
	p.Gate = &g
	md := Markdown(p)
	for _, want := range []string{"❌ **Gates failed:** drift (checked: drift)", "### Review first", "### Drift: 1 resource changed", "**Plan vs apply:** 5 of 5 planned changes applied"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	md = Markdown(payload(t, "plan_checks.json"))
	if !strings.Contains(md, "| fail | `check.health` | demo: at least 4 replicas") {
		t.Errorf("checks table missing:\n%s", md)
	}
	if !strings.Contains(md, "| Severity | Address | Why |") || !strings.Contains(md, "| high | `check.health` | Check block failed: demo: at least 4 replicas") {
		t.Errorf("a failed check's risk row lacks its address or reads badly:\n%s", md)
	}
}

func TestAStartedChangeIsIncompleteOnceTheRunEnds(t *testing.T) {
	plan := payload(t, "plan_change.json").Snapshot
	var replaced string
	for _, r := range plan.Resources {
		if r.Action == "replace" {
			replaced = r.Address
			break
		}
	}
	if replaced == "" {
		t.Fatal("fixture has no replace")
	}
	run := live.NewRun("r", nil)
	for _, l := range []string{
		`{"type":"version","ui":"1.3"}`,
		`{"type":"apply_start","hook":{"resource":{"addr":"` + replaced + `"},"action":"delete"}}`,
	} {
		run.Apply([]byte(l))
	}
	result := func() string {
		for _, item := range Compare(plan, run).Resources {
			if item.Address == replaced {
				return item.Result
			}
		}
		return ""
	}
	if got := result(); got != ResultInProgress {
		t.Errorf("while running: %q, want %q", got, ResultInProgress)
	}
	run.Apply([]byte(`{"@level":"error","type":"diagnostic","diagnostic":{"severity":"error","summary":"boom"}}`))
	if got := result(); got != ResultIncomplete {
		t.Errorf("after the run failed: %q, want %q", got, ResultIncomplete)
	}
}
