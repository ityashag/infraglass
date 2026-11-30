package report

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ityashag/infraglass/internal/inventory"
	"github.com/ityashag/infraglass/internal/live"
	"github.com/ityashag/infraglass/internal/policy"
)

// SchemaV1 names the JSON report contract. Fields are only ever added within v1; removing or
// changing one means a v2.
const SchemaV1 = "infraglass.report/v1"

// JSON is the machine-readable report CI systems consume (`export --format json`, `check --json`).
type JSON struct {
	Schema    string            `json:"schema"`
	Generated time.Time         `json:"generated"`
	Tool      JSONTool          `json:"tool"`
	Source    JSONSource        `json:"source"`
	Summary   JSONSummary       `json:"summary"`
	Changes   []JSONChange      `json:"changes"`
	Risks     []inventory.Risk  `json:"risks"`
	Findings  []JSONFinding     `json:"findings"`
	Drift     []JSONDrift       `json:"drift"`
	Checks    []inventory.Check `json:"checks"`
	Runs      []JSONRun         `json:"runs"`
	Gate      *GateResult       `json:"gate,omitempty"`
}

// JSONTool identifies the producer.
type JSONTool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// JSONSource says what was read.
type JSONSource struct {
	Kind             string `json:"kind"` // "state" or "plan"
	Label            string `json:"label"`
	TerraformVersion string `json:"terraform_version,omitempty"`
}

// JSONSummary holds the counts.
type JSONSummary struct {
	Resources   int            `json:"resources"`
	DataSources int            `json:"data_sources"`
	Modules     int            `json:"modules"`
	Actions     map[string]int `json:"actions"`
	Risks       map[string]int `json:"risks"`
	Findings    map[string]int `json:"findings"`
	Drifted     int            `json:"drifted"`
	Checks      map[string]int `json:"checks"`
}

// JSONChange is one planned change. Attribute values are left out on purpose: paths only.
type JSONChange struct {
	Address           string   `json:"address"`
	Type              string   `json:"type"`
	Module            string   `json:"module,omitempty"`
	Action            string   `json:"action"`
	Reason            string   `json:"reason,omitempty"`
	Attributes        []string `json:"attributes,omitempty"`
	ForcesReplacement []string `json:"forces_replacement,omitempty"`
	Dependents        int      `json:"dependents"`
}

// JSONFinding is one access finding.
type JSONFinding struct {
	Address   string `json:"address"`
	Severity  string `json:"severity"`
	Rule      string `json:"rule"`
	Message   string `json:"message"`
	Path      string `json:"path"`
	Statement int    `json:"statement"`
}

// JSONDrift is a resource changed outside Terraform (attribute paths only).
type JSONDrift struct {
	Address    string   `json:"address"`
	Action     string   `json:"action"`
	Attributes []string `json:"attributes,omitempty"`
}

// JSONRun summarises a recorded run.
type JSONRun struct {
	ID        string              `json:"id"`
	Status    string              `json:"status"`
	Operation string              `json:"operation,omitempty"`
	Started   *time.Time          `json:"started,omitempty"`
	Seconds   float64             `json:"seconds"`
	Summary   *live.ChangeSummary `json:"summary,omitempty"`
	Failed    []string            `json:"failed,omitempty"`
	Outcome   *Outcome            `json:"outcome,omitempty"`
}

// BuildJSON turns a payload into the v1 contract.
func BuildJSON(p Payload) JSON {
	s := p.Snapshot
	out := JSON{
		Schema: SchemaV1, Generated: p.Info.Generated,
		Tool:   JSONTool{Name: "infraglass", Version: p.Info.Version},
		Source: JSONSource{Kind: s.Source, Label: s.Label, TerraformVersion: s.TerraformVersion},
		Summary: JSONSummary{
			Resources: s.Summary.Resources, DataSources: s.Summary.DataSources, Modules: s.Summary.Modules,
			Actions: s.Summary.Actions, Risks: s.Summary.Risks, Findings: s.Summary.Findings,
			Drifted: s.Summary.Drifted, Checks: s.Summary.Checks,
		},
		Changes: []JSONChange{}, Risks: s.Risks, Findings: []JSONFinding{}, Drift: []JSONDrift{},
		Checks: s.Checks, Runs: []JSONRun{}, Gate: p.Gate,
	}
	if out.Risks == nil {
		out.Risks = []inventory.Risk{}
	}
	if out.Checks == nil {
		out.Checks = []inventory.Check{}
	}
	for _, r := range s.Resources {
		if _, ok := actionRank[r.Action]; ok && r.Action != inventory.ActionRead {
			c := JSONChange{Address: r.Address, Type: r.Type, Module: r.Module, Action: r.Action, Reason: r.ActionReason, Dependents: r.Dependents}
			for _, ch := range r.Changes {
				if ch.ForcesReplacement {
					c.ForcesReplacement = append(c.ForcesReplacement, ch.Path)
				} else {
					c.Attributes = append(c.Attributes, ch.Path)
				}
			}
			out.Changes = append(out.Changes, c)
		}
		for _, f := range r.Findings {
			out.Findings = append(out.Findings, JSONFinding{Address: r.Address, Severity: f.Severity, Rule: f.Rule, Message: f.Message, Path: f.Path, Statement: f.Statement})
		}
	}
	for _, d := range s.Drift {
		jd := JSONDrift{Address: d.Address, Action: d.Action}
		for _, c := range d.Changes {
			jd.Attributes = append(jd.Attributes, c.Path)
		}
		out.Drift = append(out.Drift, jd)
	}
	for _, r := range p.Runs {
		jr := JSONRun{ID: r.ID, Status: r.Status, Operation: r.Operation, Started: r.Started, Summary: r.Summary}
		if r.Started != nil && r.Updated != nil {
			jr.Seconds = r.Updated.Sub(*r.Started).Seconds()
		}
		for _, addr := range r.Order {
			if st := r.Resources[addr]; st != nil && st.Phase == live.PhaseErrored {
				jr.Failed = append(jr.Failed, addr)
			}
		}
		if s.Source == inventory.SourcePlan {
			jr.Outcome = Compare(s, r)
		}
		out.Runs = append(out.Runs, jr)
	}
	return out
}

// Outcome compares what a plan intended with what a run did.
type Outcome struct {
	Planned      int           `json:"planned"`
	Applied      int           `json:"applied"`
	Failed       int           `json:"failed"`
	InProgress   int           `json:"in_progress"`
	Incomplete   int           `json:"incomplete"`
	NotAttempted int           `json:"not_attempted"`
	Unplanned    int           `json:"unplanned"`
	Resources    []OutcomeItem `json:"resources"`
}

// OutcomeItem is one resource's planned action and what happened to it.
type OutcomeItem struct {
	Address string  `json:"address"`
	Planned string  `json:"planned,omitempty"`
	Result  string  `json:"result"` // applied, failed, in-progress, incomplete, not-attempted, unplanned
	Seconds float64 `json:"seconds,omitempty"`
	Error   string  `json:"error,omitempty"`
}

// Outcome results.
const (
	ResultApplied    = "applied"
	ResultFailed     = "failed"
	ResultInProgress = "in-progress"
	// ResultIncomplete is a change that started but never finished in a run that has ended,
	// such as a replace whose destroy finished and whose create never ran.
	ResultIncomplete   = "incomplete"
	ResultNotAttempted = "not-attempted"
	ResultUnplanned    = "unplanned"
)

// Compare matches a plan's changes with a run's resource events.
func Compare(plan *inventory.Snapshot, run *live.Run) *Outcome {
	o := &Outcome{Resources: []OutcomeItem{}}
	planned := map[string]string{}
	for _, r := range plan.Resources {
		switch r.Action {
		case inventory.ActionCreate, inventory.ActionUpdate, inventory.ActionReplace, inventory.ActionDelete, inventory.ActionForget:
			planned[r.Address] = r.Action
		}
	}
	addrs := make([]string, 0, len(planned))
	for a := range planned {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	for _, a := range addrs {
		item := OutcomeItem{Address: a, Planned: planned[a]}
		st := run.Resources[a]
		switch {
		case st == nil || (st.Phase == live.PhasePending && st.Started == nil):
			item.Result = ResultNotAttempted
			if run.Status == live.StatusRunning {
				item.Result = ResultInProgress
			}
		case st.Phase == live.PhaseComplete:
			item.Result = ResultApplied
		case st.Phase == live.PhaseErrored:
			item.Result = ResultFailed
			if len(st.Errors) > 0 {
				item.Error = st.Errors[0]
			}
		case run.Status == live.StatusRunning:
			item.Result = ResultInProgress
		default:
			item.Result = ResultIncomplete
		}
		if st != nil {
			item.Seconds = st.Elapsed
		}
		o.add(item)
	}
	for _, a := range run.Order {
		st := run.Resources[a]
		if _, ok := planned[a]; ok || st == nil || st.Started == nil {
			continue
		}
		o.add(OutcomeItem{Address: a, Result: ResultUnplanned, Seconds: st.Elapsed})
	}
	return o
}

func (o *Outcome) add(item OutcomeItem) {
	switch item.Result {
	case ResultApplied:
		o.Applied++
	case ResultFailed:
		o.Failed++
	case ResultInProgress:
		o.InProgress++
	case ResultIncomplete:
		o.Incomplete++
	case ResultNotAttempted:
		o.NotAttempted++
	case ResultUnplanned:
		o.Unplanned++
	}
	if item.Result != ResultUnplanned {
		o.Planned++
	}
	o.Resources = append(o.Resources, item)
}

// Gates a CI step can fail on.
var gates = map[string]string{
	"high-risk":       "any high-severity risk",
	"risk":            "any medium or high risk",
	"stateful-change": "replacing or deleting a resource that holds data",
	"delete":          "any delete or replace",
	"high-finding":    "any high-severity access finding",
	"finding":         "any medium or high access finding",
	"drift":           "any resource changed outside Terraform",
	"failed-check":    "a failed or errored precondition, postcondition, check or validation",
	"failed-run":      "a recorded run that failed",
}

// GateNames lists the valid --fail-on values, sorted.
func GateNames() []string {
	out := make([]string, 0, len(gates))
	for k := range gates {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// GateResult is whether the requested gates passed, and why not.
type GateResult struct {
	FailOn []string `json:"fail_on"`
	Passed bool     `json:"passed"`
	// Failed lists the gates in FailOn that failed.
	Failed  []string `json:"failed,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// ParseGates splits and validates a --fail-on value.
func ParseGates(spec string) ([]string, error) {
	var out []string
	for g := range strings.SplitSeq(spec, ",") {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if _, ok := gates[g]; !ok {
			return nil, fmt.Errorf("unknown gate %q (valid: %s)", g, strings.Join(GateNames(), ", "))
		}
		out = append(out, g)
	}
	return out, nil
}

// Evaluate applies gates to a payload.
func Evaluate(p Payload, failOn []string) GateResult {
	res := GateResult{FailOn: failOn, Passed: true}
	if res.FailOn == nil {
		res.FailOn = []string{}
	}
	s := p.Snapshot
	gate := ""
	fail := func(format string, args ...any) {
		res.Passed = false
		if !slices.Contains(res.Failed, gate) {
			res.Failed = append(res.Failed, gate)
		}
		res.Reasons = append(res.Reasons, fmt.Sprintf(format, args...))
	}
	sev := func(levels ...string) func(string) bool {
		return func(s string) bool {
			return slices.Contains(levels, s)
		}
	}
	for _, g := range failOn {
		gate = g
		switch g {
		case "high-risk", "risk":
			match := sev(policy.SeverityHigh)
			if g == "risk" {
				match = sev(policy.SeverityHigh, policy.SeverityMedium)
			}
			for _, r := range s.Risks {
				if match(r.Severity) {
					fail("%s (%s): %s", g, r.Severity, r.Message)
				}
			}
		case "stateful-change":
			for _, r := range s.Risks {
				if r.Kind == inventory.RiskStatefulReplace || r.Kind == inventory.RiskStatefulDelete {
					fail("stateful-change: %s", r.Message+" ("+r.Address+")")
				}
			}
		case "delete":
			for _, r := range s.Resources {
				if r.Action == inventory.ActionDelete || r.Action == inventory.ActionReplace {
					verb := map[string]string{inventory.ActionDelete: "deleted", inventory.ActionReplace: "replaced"}[r.Action]
					fail("delete: %s will be %s", r.Address, verb)
				}
			}
		case "high-finding", "finding":
			match := sev(policy.SeverityHigh)
			if g == "finding" {
				match = sev(policy.SeverityHigh, policy.SeverityMedium)
			}
			for _, r := range s.Resources {
				for _, f := range r.Findings {
					if match(f.Severity) {
						fail("%s: %s on %s", g, f.Message, r.Address)
					}
				}
			}
		case "drift":
			for _, d := range s.Drift {
				fail("drift: %s changed outside Terraform", d.Address)
			}
		case "failed-check":
			for _, c := range s.Checks {
				if c.Status == "fail" || c.Status == "error" {
					fail("failed-check: %s %s", c.Address, c.Status)
				}
			}
		case "failed-run":
			for _, r := range p.Runs {
				if r.Status == live.StatusFailed {
					fail("failed-run: %s failed", r.ID)
				}
			}
		}
	}
	return res
}
